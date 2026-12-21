package main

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
	"strings"
	"sync"
	"time"
)

var errObjectNotFound = errors.New("object not found")

type documentSource interface {
	Documents(ctx context.Context, start, end time.Time) ([]sourceDocument, error)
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

func (s *fileDocumentSource) Documents(_ context.Context, _, _ time.Time) ([]sourceDocument, error) {
	p := s.cfg.Source.File.Path
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("read file %s: %w", p, err)
	}
	return parseDocument(data, p, s.cfg.Source.Format, s.cfg.Source.File.Delimiter, nil)
}

type s3DocumentSource struct {
	cfg        *Config
	httpClient *http.Client
	cacheMu    sync.Mutex
	cache      map[string]cachedDocument
}

type cachedDocument struct {
	documents []sourceDocument
	fetchedAt time.Time
}

func newS3DocumentSource(cfg *Config) (*s3DocumentSource, error) {
	s := cfg.Source.S3
	if s == nil {
		return nil, fmt.Errorf("s3 source config is missing")
	}
	return &s3DocumentSource{
		cfg:        cfg,
		httpClient: &http.Client{Timeout: cfg.RequestTimeoutDuration},
		cache:      make(map[string]cachedDocument),
	}, nil
}

func (s *s3DocumentSource) Documents(ctx context.Context, start, end time.Time) ([]sourceDocument, error) {
	s3cfg := s.cfg.Source.S3
	pattern := s3cfg.ObjectPattern
	if strings.Contains(pattern, "{date}") {
		loc := s.cfg.dateLocation()
		startLocal := start.In(loc)
		endLocal := end.In(loc)
		day := time.Date(startLocal.Year(), startLocal.Month(), startLocal.Day(), 0, 0, 0, 0, loc)
		all := make([]sourceDocument, 0)
		for day.Before(endLocal) {
			dayValue := day
			key := s.objectKey(pattern, s3cfg.DateLayout, dayValue)
			documents, err := s.fetch(ctx, key, &dayValue)
			if err != nil {
				if errors.Is(err, errObjectNotFound) {
					day = day.AddDate(0, 0, 1)
					continue
				}
				return nil, err
			}
			all = append(all, documents...)
			day = day.AddDate(0, 0, 1)
		}
		return all, nil
	}
	key := s.objectKey(pattern, s3cfg.DateLayout, start)
	return s.fetch(ctx, key, nil)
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
	now := time.Now().UTC()
	s.cacheMu.Lock()
	entry, ok := s.cache[key]
	if ok && now.Sub(entry.fetchedAt) < 30*time.Minute {
		s.cacheMu.Unlock()
		return cloneDocuments(entry.documents), nil
	}
	s.cacheMu.Unlock()

	body, err := s.getObject(ctx, key)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, fmt.Errorf("read S3 object %s: %w", key, err)
	}
	docs, err := parseDocument(data, key, s.cfg.Source.Format, s.cfg.Source.S3.Delimiter, fallbackDate)
	if err != nil {
		return nil, err
	}
	s.cacheMu.Lock()
	s.cache[key] = cachedDocument{documents: docs, fetchedAt: now}
	s.cacheMu.Unlock()
	return cloneDocuments(docs), nil
}

func cloneDocuments(input []sourceDocument) []sourceDocument {
	out := make([]sourceDocument, len(input))
	for i, doc := range input {
		copied := doc
		if doc.FallbackDate != nil {
			day := *doc.FallbackDate
			copied.FallbackDate = &day
		}
		out[i] = copied
	}
	return out
}

func (s *s3DocumentSource) getObject(ctx context.Context, key string) (io.ReadCloser, error) {
	s3cfg := s.cfg.Source.S3
	endpoint, err := url.Parse(s3cfg.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse S3 endpoint: %w", err)
	}
	u := *endpoint
	if s3cfg.PathStyle == nil || *s3cfg.PathStyle {
		u.Path = strings.TrimRight(u.Path, "/") + "/" + s3cfg.Bucket + "/" + key
	} else {
		u.Host = s3cfg.Bucket + "." + u.Host
		u.Path = strings.TrimRight(u.Path, "/") + "/" + key
	}
	u.RawPath = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create S3 request for %s: %w", key, err)
	}
	if s3cfg.AccessKey != "" && s3cfg.SecretKey != "" {
		signS3Request(req, s3cfg, time.Now().UTC())
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get S3 object %s: %w", key, err)
	}
	if resp.StatusCode == http.StatusNotFound {
		resp.Body.Close()
		return nil, errObjectNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("get S3 object %s: status %s: %s", key, resp.Status, strings.TrimSpace(string(body)))
	}
	return resp.Body, nil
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

func sha256Hex(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, value string) []byte {
	h := hmac.New(sha256.New, key)
	_, _ = h.Write([]byte(value))
	return h.Sum(nil)
}
