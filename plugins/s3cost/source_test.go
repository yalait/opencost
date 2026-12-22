package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func collectDocuments(source documentSource, start, end time.Time) ([]sourceDocument, error) {
	docs := make([]sourceDocument, 0)
	err := source.EachDocument(context.Background(), start, end, func(doc sourceDocument) error {
		docs = append(docs, doc)
		return nil
	})
	return docs, err
}

func TestS3SourceDownloadsDailyObjectAndSignsRequest(t *testing.T) {
	requests := make([]string, 0)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.URL.Path)
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test-key/") {
			t.Errorf("Authorization = %q", r.Header.Get("Authorization"))
		}
		if r.URL.Path != "/reports-bucket/prefix/20261221.csv" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("date,service_id,service_name,cost,credit,currency\n2026-12-21,svc,Service,10,-1,USD\n"))
	}))
	defer server.Close()

	cfg := &Config{
		CostSource:             "cloud",
		AccountName:            "acct",
		TimezoneLocation:       time.UTC,
		RequestTimeoutDuration: 5 * time.Second,
		Source: SourceConfig{
			Type:   "s3",
			Format: "csv",
			S3: &S3Config{
				Bucket:        "reports-bucket",
				Prefix:        "prefix",
				ObjectPattern: "{date}.csv",
				Endpoint:      server.URL,
				Region:        "eu-west-1",
				PathStyle:     new(true),
				AccessKey:     "test-key",
				SecretKey:     "test-secret",
				DateLayout:    "20060102",
				Delimiter:     ",",
			},
		},
	}
	source, err := newS3DocumentSource(cfg)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	docs, err := collectDocuments(source, day, day.Add(24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 {
		t.Fatalf("docs = %d, want 1", len(docs))
	}
	if docs[0].FallbackDate == nil || docs[0].FallbackDate.Format("2006-01-02") != "2026-12-21" {
		t.Errorf("fallback date = %v", docs[0].FallbackDate)
	}
	if len(requests) == 0 || requests[0] != "/reports-bucket/prefix/20261221.csv" {
		t.Errorf("requests = %v", requests)
	}
}

func TestS3SourceDeduplicatesSameDailyKey(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		_, _ = w.Write([]byte("date,service_id,cost\n2026-12-01,svc,10\n"))
	}))
	defer server.Close()
	cfg := &Config{
		TimezoneLocation:       time.UTC,
		RequestTimeoutDuration: 5 * time.Second,
		Source: SourceConfig{
			Type:   "s3",
			Format: "csv",
			S3: &S3Config{
				Bucket:        "b",
				ObjectPattern: "{date}.csv",
				Endpoint:      server.URL,
				Region:        "us-east-1",
				PathStyle:     new(true),
				DateLayout:    "200601",
				Delimiter:     ",",
			},
		},
	}
	source, err := newS3DocumentSource(cfg)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	docs, err := collectDocuments(source, start, start.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 || requests != 1 {
		t.Fatalf("docs = %d, requests = %d, want 1/1", len(docs), requests)
	}
}

func TestS3SourceSkipsMissingDailyObject(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer server.Close()
	cfg := &Config{
		TimezoneLocation:       time.UTC,
		RequestTimeoutDuration: 5 * time.Second,
		Source: SourceConfig{
			Type: "s3",
			S3: &S3Config{
				Bucket:        "b",
				ObjectPattern: "{date}.csv",
				Endpoint:      server.URL,
				Region:        "us-east-1",
				PathStyle:     new(true),
				DateLayout:    "20060102",
				Delimiter:     ",",
			},
		},
	}
	source, err := newS3DocumentSource(cfg)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	docs, err := collectDocuments(source, day, day.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 0 {
		t.Fatalf("docs = %d, want 0", len(docs))
	}
}
