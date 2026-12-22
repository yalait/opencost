package s3billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

var errObjectNotFound = errors.New("object not found")

type documentSource interface {
	EachDocument(ctx context.Context, start, end time.Time, fn func(sourceDocument) error) error
}

func newDocumentSource(cfg *Config) (documentSource, error) {
	switch cfg.Source.Type {
	case "s3":
		return newS3DocumentSource(cfg)
	case "file":
		return &fileDocumentSource{cfg: cfg}, nil
	default:
		return nil, fmt.Errorf("unsupported source type %q", cfg.Source.Type)
	}
}

type fileDocumentSource struct {
	cfg *Config
}

func (s *fileDocumentSource) EachDocument(_ context.Context, _, _ time.Time, fn func(sourceDocument) error) error {
	p := s.cfg.Source.File.Path
	f, err := os.Open(p)
	if err != nil {
		return fmt.Errorf("read source file: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxDocumentBytes+1))
	if err != nil {
		return fmt.Errorf("read source file: %w", err)
	}
	if len(data) > maxDocumentBytes {
		return fmt.Errorf("source file exceeds size limit")
	}
	documents, err := parseDocument(data, path.Base(p), s.cfg.Source.Format, s.cfg.Source.File.Delimiter, nil)
	if err != nil {
		return err
	}
	for _, doc := range documents {
		if err := fn(doc); err != nil {
			return err
		}
	}
	return nil
}

type s3DocumentSource struct {
	cfg        *Config
	httpClient *http.Client
}

func newS3DocumentSource(cfg *Config) (*s3DocumentSource, error) {
	s := cfg.Source.S3
	if s == nil {
		return nil, fmt.Errorf("s3 source config is missing")
	}
	return &s3DocumentSource{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: cfg.RequestTimeoutDuration,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (s *s3DocumentSource) EachDocument(ctx context.Context, start, end time.Time, fn func(sourceDocument) error) error {
	s3cfg := s.cfg.Source.S3
	pattern := s3cfg.ObjectPattern
	if strings.Contains(pattern, "{date}") {
		loc := s.cfg.dateLocation()
		startLocal := start.In(loc)
		endLocal := end.In(loc)
		day := time.Date(startLocal.Year(), startLocal.Month(), startLocal.Day(), 0, 0, 0, 0, loc)
		seenKeys := make(map[string]struct{})
		for day.Before(endLocal) {
			dayValue := day
			key := s.objectKey(pattern, s3cfg.DateLayout, dayValue)
			if _, seen := seenKeys[key]; seen {
				day = day.AddDate(0, 0, 1)
				continue
			}
			seenKeys[key] = struct{}{}
			documents, err := s.fetch(ctx, key, &dayValue)
			if err != nil {
				if errors.Is(err, errObjectNotFound) {
					day = day.AddDate(0, 0, 1)
					continue
				}
				return err
			}
			for _, doc := range documents {
				if err := fn(doc); err != nil {
					return err
				}
			}
			day = day.AddDate(0, 0, 1)
		}
		return nil
	}
	key := s.objectKey(pattern, s3cfg.DateLayout, start)
	documents, err := s.fetch(ctx, key, nil)
	if err != nil {
		return err
	}
	for _, doc := range documents {
		if err := fn(doc); err != nil {
			return err
		}
	}
	return nil
}

func (s *s3DocumentSource) objectKey(pattern, dateLayout string, day time.Time) string {
	key := strings.ReplaceAll(pattern, "{date}", day.Format(dateLayout))
	prefix := strings.Trim(s.cfg.Source.S3.Prefix, "/")
	key = strings.TrimPrefix(key, "/")
	if prefix != "" && !strings.HasPrefix(key, prefix+"/") {
		key = prefix + "/" + key
	}
	return key
}

func (s *s3DocumentSource) fetch(ctx context.Context, key string, fallbackDate *time.Time) ([]sourceDocument, error) {
	body, err := s.getObject(ctx, key)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, maxDocumentBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read S3 object: %w", err)
	}
	if len(data) > maxDocumentBytes {
		return nil, fmt.Errorf("S3 object exceeds size limit")
	}
	return parseDocument(data, key, s.cfg.Source.Format, s.cfg.Source.S3.Delimiter, fallbackDate)
}

func (s *s3DocumentSource) getObject(ctx context.Context, key string) (io.ReadCloser, error) {
	s3cfg := s.cfg.Source.S3
	endpoint, err := url.Parse(s3cfg.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse S3 endpoint")
	}
	u := *endpoint
	basePath := strings.TrimRight(u.Path, "/")
	if s3cfg.PathStyle == nil || *s3cfg.PathStyle {
		u.Path = basePath + "/" + s3cfg.Bucket + "/" + key
	} else {
		u.Host = s3cfg.Bucket + "." + u.Host
		u.Path = basePath + "/" + key
	}
	encodedPath := awsEncodePath(u.Path)
	u.RawPath = encodedPath
	if u.EscapedPath() != encodedPath {
		return nil, fmt.Errorf("invalid S3 object path")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create S3 request")
	}
	if s3cfg.AccessKey != "" && s3cfg.SecretKey != "" {
		signS3Request(req, s3cfg, time.Now().UTC())
	}
	var lastErr error
	for attempt := range 3 {
		resp, err := s.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("get S3 object: request failed")
			if attempt < 2 {
				if err := sleepWithContext(ctx, time.Duration(attempt+1)*250*time.Millisecond); err != nil {
					return nil, err
				}
				continue
			}
			return nil, lastErr
		}
		if resp.StatusCode == http.StatusNotFound {
			resp.Body.Close()
			return nil, errObjectNotFound
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return resp.Body, nil
		}
		if retryableS3Status(resp.StatusCode) && attempt < 2 {
			resp.Body.Close()
			lastErr = fmt.Errorf("get S3 object: status %s", resp.Status)
			if err := sleepWithContext(ctx, time.Duration(attempt+1)*250*time.Millisecond); err != nil {
				return nil, err
			}
			continue
		}
		resp.Body.Close()
		return nil, fmt.Errorf("get S3 object: status %s", resp.Status)
	}
	return nil, lastErr
}

func retryableS3Status(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func signS3Request(req *http.Request, cfg *S3Config, now time.Time) {
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	payloadHash := sha256Hex("")
	host := req.URL.Host
	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalHeaders := "host:" + host + "\n" +
		"x-amz-content-sha256:" + payloadHash + "\n" +
		"x-amz-date:" + amzDate + "\n"
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"
	if cfg.SessionToken != "" {
		req.Header.Set("X-Amz-Security-Token", cfg.SessionToken)
		canonicalHeaders += "x-amz-security-token:" + cfg.SessionToken + "\n"
		signedHeaders += ";x-amz-security-token"
	}
	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		"",
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		dateStamp + "/" + cfg.Region + "/s3/aws4_request",
		sha256Hex(canonicalRequest),
	}, "\n")
	signingKey := hmacSHA256([]byte("AWS4"+cfg.SecretKey), dateStamp)
	signingKey = hmacSHA256(signingKey, cfg.Region)
	signingKey = hmacSHA256(signingKey, "s3")
	signingKey = hmacSHA256(signingKey, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(signingKey, stringToSign))
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+cfg.AccessKey+"/"+dateStamp+"/"+cfg.Region+"/s3/aws4_request, SignedHeaders="+signedHeaders+", Signature="+signature)
}

func awsEncodePath(value string) string {
	segments := strings.Split(value, "/")
	for i := range segments {
		segments[i] = awsURIEncode(segments[i])
	}
	return strings.Join(segments, "/")
}

func awsURIEncode(value string) string {
	var b strings.Builder
	for i := range len(value) {
		c := value[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
			continue
		}
		b.WriteString(fmt.Sprintf("%%%02X", c))
	}
	return b.String()
}

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, value string) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(value))
	return h.Sum(nil)
}
