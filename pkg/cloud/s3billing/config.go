package s3billing

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultRequestTimeout = 5 * time.Minute
	defaultS3Endpoint     = "https://s3.amazonaws.com"
	defaultS3Region       = "us-east-1"
	defaultObjectPattern  = "{date}.csv"
	defaultDateFormat     = "20060102"
)

type Config struct {
	CostSource     string   `json:"cost_source,omitempty"`
	AccountName    string   `json:"account_name,omitempty"`
	Currency       string   `json:"currency,omitempty"`
	Timezone       string   `json:"timezone,omitempty"`
	RequestTimeout string   `json:"request_timeout,omitempty"`
	DateLayouts    []string `json:"date_layouts,omitempty"`
	// ResourceNameAsProviderID uses the resolved Kubernetes resource name as
	// CloudCost ProviderID, making individual VMs visible in the default
	// Cloud Costs view instead of collapsing them by SKU.
	ResourceNameAsProviderID bool         `json:"resource_name_as_provider_id,omitempty"`
	Source                   SourceConfig `json:"source"`
	Fields                   FieldMapping `json:"fields,omitempty"`
	Filters                  Filters      `json:"filters,omitempty"`

	TimezoneLocation       *time.Location `json:"-"`
	RequestTimeoutDuration time.Duration  `json:"-"`
}

type SourceConfig struct {
	Type   string      `json:"type"`
	Format string      `json:"format,omitempty"`
	S3     *S3Config   `json:"s3,omitempty"`
	File   *FileConfig `json:"file,omitempty"`
}

type S3Config struct {
	Bucket        string `json:"bucket,omitempty"`
	Prefix        string `json:"prefix,omitempty"`
	ObjectPattern string `json:"object_pattern,omitempty"`
	Endpoint      string `json:"endpoint,omitempty"`
	Region        string `json:"region,omitempty"`
	PathStyle     *bool  `json:"path_style,omitempty"`
	AccessKey     string `json:"access_key,omitempty"`
	SecretKey     string `json:"secret_key,omitempty"`
	SessionToken  string `json:"session_token,omitempty"`
	DateLayout    string `json:"date_layout,omitempty"`
	Delimiter     string `json:"delimiter,omitempty"`
}

type FileConfig struct {
	Path      string `json:"path"`
	Delimiter string `json:"delimiter,omitempty"`
}

type FieldMapping struct {
	Date           string `json:"date,omitempty"`
	ServiceID      string `json:"service_id,omitempty"`
	ServiceName    string `json:"service_name,omitempty"`
	ListCost       string `json:"list_cost,omitempty"`
	BilledCost     string `json:"billed_cost,omitempty"`
	Credit         string `json:"credit,omitempty"`
	Currency       string `json:"currency,omitempty"`
	AccountID      string `json:"account_id,omitempty"`
	AccountName    string `json:"account_name,omitempty"`
	CloudID        string `json:"cloud_id,omitempty"`
	CloudName      string `json:"cloud_name,omitempty"`
	FolderID       string `json:"folder_id,omitempty"`
	FolderName     string `json:"folder_name,omitempty"`
	ResourceID     string `json:"resource_id,omitempty"`
	ResourceName   string `json:"resource_name,omitempty"`
	ResourceType   string `json:"resource_type,omitempty"`
	SKUID          string `json:"sku_id,omitempty"`
	SKUName        string `json:"sku_name,omitempty"`
	Description    string `json:"description,omitempty"`
	ChargeCategory string `json:"charge_category,omitempty"`
	Zone           string `json:"zone,omitempty"`
	UsageQuantity  string `json:"usage_quantity,omitempty"`
	UsageUnit      string `json:"usage_unit,omitempty"`
}

type Filters struct {
	AccountIDs []string `json:"account_ids,omitempty"`
	CloudIDs   []string `json:"cloud_ids,omitempty"`
	FolderIDs  []string `json:"folder_ids,omitempty"`
	ServiceIDs []string `json:"service_ids,omitempty"`
}

func loadConfig(path string) (*Config, string, error) {
	base := filepath.Base(path)
	const suffix = "_config.json"
	if !strings.HasSuffix(base, suffix) {
		return nil, "", fmt.Errorf("plugin config filename must have the form <plugin-name>_config.json, got %q", base)
	}
	domain := strings.TrimSuffix(base, suffix)
	if domain == "" {
		return nil, "", fmt.Errorf("plugin name is empty in config filename %q", base)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", fmt.Errorf("read config: %w", err)
	}
	cfg := &Config{}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(cfg); err != nil {
		return nil, "", fmt.Errorf("parse config: %w", err)
	}
	if err := cfg.normalize(domain); err != nil {
		return nil, "", err
	}
	return cfg, domain, nil
}

func (c *Config) normalize(domain string) error {
	c.CostSource = strings.TrimSpace(c.CostSource)
	if c.CostSource == "" {
		c.CostSource = domain
	}
	c.AccountName = strings.TrimSpace(c.AccountName)
	if c.AccountName == "" {
		c.AccountName = c.CostSource
	}
	c.Currency = strings.ToUpper(strings.TrimSpace(c.Currency))
	c.Timezone = strings.TrimSpace(c.Timezone)
	if c.Timezone == "" {
		c.Timezone = "UTC"
	}
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return fmt.Errorf("invalid timezone %q: %w", c.Timezone, err)
	}
	c.TimezoneLocation = loc

	if c.RequestTimeout == "" {
		c.RequestTimeoutDuration = defaultRequestTimeout
	} else {
		d, err := time.ParseDuration(c.RequestTimeout)
		if err != nil || d <= 0 {
			return fmt.Errorf("invalid request_timeout %q", c.RequestTimeout)
		}
		c.RequestTimeoutDuration = d
	}

	if len(c.DateLayouts) == 0 {
		c.DateLayouts = []string{
			"2006-01-02",
			"2006-01-02T15:04:05Z07:00",
			"2006-01-02 15:04:05",
			"2006/01/02",
			"02.01.2006",
			"20060102",
		}
	}

	c.Source.Type = strings.ToLower(strings.TrimSpace(c.Source.Type))
	c.Source.Format = strings.ToLower(strings.TrimSpace(c.Source.Format))
	if c.Source.Format == "" {
		c.Source.Format = "auto"
	}
	switch c.Source.Format {
	case "auto", "csv", "xlsx":
	default:
		return fmt.Errorf("unsupported source.format %q (supported: auto, csv, xlsx)", c.Source.Format)
	}
	if c.Source.Type == "" {
		switch {
		case c.Source.S3 != nil && c.Source.File == nil:
			c.Source.Type = "s3"
		case c.Source.File != nil && c.Source.S3 == nil:
			c.Source.Type = "file"
		default:
			return fmt.Errorf("source.type is required (supported: s3, file)")
		}
	}
	switch c.Source.Type {
	case "s3":
		if c.Source.S3 == nil {
			return fmt.Errorf("source.s3 is required for source.type=s3")
		}
		if err := normalizeS3(c.Source.S3); err != nil {
			return err
		}
	case "file":
		if c.Source.File == nil || strings.TrimSpace(c.Source.File.Path) == "" {
			return fmt.Errorf("source.file.path is required for source.type=file")
		}
		c.Source.File.Path = strings.TrimSpace(c.Source.File.Path)
	default:
		return fmt.Errorf("unsupported source.type %q (supported: s3, file)", c.Source.Type)
	}
	return nil
}

func normalizeS3(s *S3Config) error {
	s.Bucket = strings.TrimSpace(s.Bucket)
	if s.Bucket == "" {
		s.Bucket = strings.TrimSpace(os.Getenv("S3_BUCKET"))
	}
	if s.Bucket == "" {
		return fmt.Errorf("source.s3.bucket is required")
	}
	if !validBucketName(s.Bucket) {
		return fmt.Errorf("source.s3.bucket contains invalid characters")
	}
	s.Prefix = strings.TrimSpace(s.Prefix)
	if s.Prefix == "" {
		s.Prefix = strings.TrimSpace(os.Getenv("S3_PREFIX"))
	}
	s.ObjectPattern = strings.TrimSpace(s.ObjectPattern)
	if s.ObjectPattern == "" {
		s.ObjectPattern = defaultObjectPattern
	}
	s.Endpoint = strings.TrimSpace(s.Endpoint)
	if s.Endpoint == "" {
		s.Endpoint = firstEnv("S3_ENDPOINT", "AWS_ENDPOINT_URL")
	}
	if s.Endpoint == "" {
		s.Endpoint = defaultS3Endpoint
	}
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("invalid source.s3.endpoint")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("source.s3.endpoint must not contain userinfo, query or fragment")
	}
	host := strings.ToLower(u.Hostname())
	secure := u.Scheme == "https"
	local := u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")
	if !secure && !local {
		return fmt.Errorf("source.s3.endpoint must use https")
	}
	s.Region = strings.TrimSpace(s.Region)
	if s.Region == "" {
		s.Region = firstEnv("S3_REGION", "AWS_DEFAULT_REGION", "AWS_REGION")
	}
	if s.Region == "" {
		s.Region = defaultS3Region
	}
	if s.PathStyle == nil {
		v := true
		s.PathStyle = &v
	}
	if s.AccessKey == "" {
		s.AccessKey = firstEnv("S3_ACCESS_KEY", "AWS_ACCESS_KEY_ID")
	}
	if s.SecretKey == "" {
		s.SecretKey = firstEnv("S3_SECRET_KEY", "AWS_SECRET_ACCESS_KEY")
	}
	if s.SessionToken == "" {
		s.SessionToken = firstEnv("S3_SESSION_TOKEN", "AWS_SESSION_TOKEN")
	}
	if (s.AccessKey == "") != (s.SecretKey == "") {
		return fmt.Errorf("source.s3.access_key and source.s3.secret_key must be set together")
	}
	if s.DateLayout == "" {
		s.DateLayout = defaultDateFormat
	}
	if s.Delimiter == "" {
		s.Delimiter = ","
	}
	return nil
}

func firstEnv(names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}

func validBucketName(bucket string) bool {
	if len(bucket) == 0 || len(bucket) > 255 || strings.Contains(bucket, "..") {
		return false
	}
	for _, r := range bucket {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func (c *Config) dateLocation() *time.Location {
	if c.TimezoneLocation == nil {
		return time.UTC
	}
	return c.TimezoneLocation
}

func stringInSlice(value string, values []string) bool {
	for _, item := range values {
		if value == item {
			return true
		}
	}
	return false
}
