package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	pb "github.com/opencost/opencost/core/pkg/model/pb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestPluginGetCustomCostsFromFile(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "report.csv")
	csv := "date,service_id,service_name,cost,credit,currency,account_id\n" +
		"2026-12-21,svc-compute,Compute,10.5,-0.5,USD,acct-1\n" +
		"2026-12-21,svc-compute,Compute,4,-1,USD,acct-1\n" +
		"2026-12-21,svc-storage,Storage,5,0,USD,acct-1\n"
	if err := os.WriteFile(csvPath, []byte(csv), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "s3cost_config.json")
	config := `{"cost_source":"cloud","account_name":"acct-1","source":{"type":"file","file":{"path":"` + csvPath + `"}}}`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, domain, err := loadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := newS3CostPlugin(cfg, domain)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	responses := plugin.GetCustomCosts(&pb.CustomCostRequest{
		Start:      timestamppb.New(day),
		End:        timestamppb.New(day.Add(24 * time.Hour)),
		Resolution: durationpb.New(24 * time.Hour),
	})
	if len(responses) != 1 {
		t.Fatalf("responses = %d, want 1", len(responses))
	}
	resp := responses[0]
	if len(resp.Errors) != 0 {
		t.Fatalf("errors = %v", resp.Errors)
	}
	if resp.Currency != "USD" || resp.CostSource != "cloud" || resp.Domain != "s3cost" {
		t.Errorf("response metadata = currency %q source %q domain %q", resp.Currency, resp.CostSource, resp.Domain)
	}
	if len(resp.Costs) != 2 {
		t.Fatalf("costs = %d, want 2: %+v", len(resp.Costs), resp.Costs)
	}
	costs := map[string]*pb.CustomCost{}
	for _, cost := range resp.Costs {
		costs[cost.Labels["service_id"]] = cost
	}
	compute := costs["svc-compute"]
	if compute == nil {
		t.Fatal("missing compute cost")
	}
	if compute.ListCost != 14.5 || compute.BilledCost != 13 {
		t.Errorf("compute list/billed = %v/%v, want 14.5/13", compute.ListCost, compute.BilledCost)
	}
	storage := costs["svc-storage"]
	if storage == nil || storage.ListCost != 5 || storage.BilledCost != 5 {
		t.Errorf("storage cost = %+v", storage)
	}
}

func TestPluginHourlyWindowHasNoDailyCosts(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "daily_config.json")
	config := `{"source":{"type":"file","file":{"path":"` + filepath.Join(dir, "missing.csv") + `"}}}`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, domain, err := loadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := newS3CostPlugin(cfg, domain)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	responses := plugin.GetCustomCosts(&pb.CustomCostRequest{
		Start:      timestamppb.New(start),
		End:        timestamppb.New(start.Add(2 * time.Hour)),
		Resolution: durationpb.New(time.Hour),
	})
	if len(responses) != 2 {
		t.Fatalf("responses = %d, want 2", len(responses))
	}
	for _, resp := range responses {
		if len(resp.Errors) != 0 {
			t.Errorf("hourly response errors = %v", resp.Errors)
		}
		if len(resp.Costs) != 0 {
			t.Errorf("hourly response costs = %d, want 0", len(resp.Costs))
		}
		if resp.Metadata["granularity"] != "daily" {
			t.Errorf("granularity = %q, want daily", resp.Metadata["granularity"])
		}
	}
}

func TestPluginRejectsInvalidResolution(t *testing.T) {
	cfg := &Config{CostSource: "cloud", AccountName: "acct", TimezoneLocation: time.UTC, Source: SourceConfig{Type: "file", File: &FileConfig{Path: "/nonexistent"}}}
	plugin := &S3CostPlugin{config: cfg, domain: "s3cost"}
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	for _, resolution := range []time.Duration{0, -time.Hour, 30 * time.Second} {
		responses := plugin.GetCustomCosts(&pb.CustomCostRequest{
			Start:      timestamppb.New(day),
			End:        timestamppb.New(day.Add(24 * time.Hour)),
			Resolution: durationpb.New(resolution),
		})
		if len(responses) != 1 || len(responses[0].Errors) == 0 {
			t.Errorf("resolution %v: responses = %+v, want error", resolution, responses)
		}
	}
}

func TestPluginRejectsConflictingCurrency(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "report.csv")
	if err := os.WriteFile(csvPath, []byte("date,service_id,cost,currency\n2026-12-21,svc,1,EUR\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "money_config.json")
	config := `{"currency":"USD","source":{"type":"file","file":{"path":"` + csvPath + `"}}}`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, domain, err := loadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := newS3CostPlugin(cfg, domain)
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	responses := plugin.GetCustomCosts(&pb.CustomCostRequest{
		Start:      timestamppb.New(day),
		End:        timestamppb.New(day.Add(24 * time.Hour)),
		Resolution: durationpb.New(24 * time.Hour),
	})
	if len(responses) != 1 || len(responses[0].Errors) == 0 {
		t.Fatalf("responses = %+v, want currency conflict error", responses)
	}
}

func TestPluginUnalignedEndReturnsFullDayPrefix(t *testing.T) {
	dir := t.TempDir()
	csvPath := filepath.Join(dir, "report.csv")
	csv := "date,service_id,cost\n2026-12-20,svc-day-1,10\n2026-12-21,svc-day-2,99\n"
	if err := os.WriteFile(csvPath, []byte(csv), 0o600); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "daily_config.json")
	config := `{"source":{"type":"file","file":{"path":"` + csvPath + `"}}}`
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, domain, err := loadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	plugin, err := newS3CostPlugin(cfg, domain)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 21, 16, 55, 0, 0, time.UTC)
	responses := plugin.GetCustomCosts(&pb.CustomCostRequest{
		Start:      timestamppb.New(start),
		End:        timestamppb.New(end),
		Resolution: durationpb.New(24 * time.Hour),
	})
	if len(responses) != 1 {
		t.Fatalf("responses = %d, want 1: %+v", len(responses), responses)
	}
	resp := responses[0]
	if len(resp.Errors) != 0 {
		t.Fatalf("errors = %v", resp.Errors)
	}
	if resp.Start.AsTime().UTC() != start || resp.End.AsTime().UTC() != start.Add(24*time.Hour) {
		t.Errorf("window = %s - %s, want one full day", resp.Start.AsTime(), resp.End.AsTime())
	}
	if len(resp.Costs) != 1 || resp.Costs[0].Labels["service_id"] != "svc-day-1" || resp.Costs[0].ListCost != 10 {
		t.Fatalf("costs = %+v, want full day 2026-12-20 cost", resp.Costs)
	}
}

func TestPluginBadRequestReturnsError(t *testing.T) {
	cfg := &Config{
		CostSource:             "cloud",
		AccountName:            "acct",
		TimezoneLocation:       time.UTC,
		RequestTimeoutDuration: time.Second,
		Source:                 SourceConfig{Type: "file", File: &FileConfig{Path: "/nonexistent"}},
	}
	plugin := &S3CostPlugin{config: cfg, domain: "s3cost"}
	responses := plugin.GetCustomCosts(&pb.CustomCostRequest{})
	if len(responses) != 1 || len(responses[0].Errors) == 0 {
		t.Fatalf("responses = %+v, want one error response", responses)
	}
}
