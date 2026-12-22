package config

import (
	"encoding/json"
	"testing"

	"github.com/opencost/opencost/pkg/cloud"
	"github.com/opencost/opencost/pkg/cloud/s3billing"
)

func TestS3BillingConfigurationsUnmarshal(t *testing.T) {
	payload := []byte(`{
		"s3billing": {
			"integrations": [{
				"provider_name": "Yandex",
				"integration_key": "yandex-billing",
				"source": {
					"type": "file",
					"file": {"path": "/tmp/billing.csv"}
				}
			}]
		}
	}`)
	configs := &Configurations{}
	if err := json.Unmarshal(payload, configs); err != nil {
		t.Fatal(err)
	}
	items := configs.ToSlice()
	if len(items) != 1 {
		t.Fatalf("expected 1 integration, got %d", len(items))
	}
	if items[0].Key() != "yandex-billing" {
		t.Fatalf("unexpected key %q", items[0].Key())
	}
	if items[0].Provider() != "Yandex" {
		t.Fatalf("unexpected provider %q", items[0].Provider())
	}
	if err := items[0].Validate(); err != nil {
		t.Fatal(err)
	}
	configType, err := ConfigTypeFromConfig(items[0])
	if err != nil {
		t.Fatal(err)
	}
	if configType != S3BillingConfigType {
		t.Fatalf("unexpected config type %q", configType)
	}
}

type refreshingS3BillingWatcher struct{}

func (refreshingS3BillingWatcher) GetConfigs() []cloud.KeyedConfig {
	return []cloud.KeyedConfig{
		&s3billing.CostConfiguration{
			Config: s3billing.Config{
				Source: s3billing.SourceConfig{
					Type: "s3",
					S3: &s3billing.S3Config{
						Bucket:        "reports",
						Prefix:        "daily/",
						ObjectPattern: "{date}.csv",
					},
				},
			},
			ProviderName:   "Yandex",
			IntegrationKey: "yandex-billing",
		},
	}
}

type countingConfigObserver struct {
	puts int
	sets int
	dels int
	last map[string]cloud.KeyedConfig
}

func (o *countingConfigObserver) PutConfig(cfg cloud.KeyedConfig) {
	o.puts++
	o.last[cfg.Key()] = cfg
}

func (o *countingConfigObserver) DeleteConfig(key string) {
	o.dels++
	delete(o.last, key)
}

func (o *countingConfigObserver) SetConfigs(configs map[string]cloud.KeyedConfig) {
	o.sets++
	o.last = configs
}

func TestControllerS3BillingWatcherDoesNotRestartOnPull(t *testing.T) {
	t.Setenv("S3_ACCESS_KEY", "env-access")
	t.Setenv("S3_SECRET_KEY", "env-secret")
	observer := &countingConfigObserver{last: map[string]cloud.KeyedConfig{}}
	controller := &Controller{
		storage:   &MemoryControllerStorage{},
		watchers:  map[ConfigSource]cloud.KeyedConfigWatcher{MultiCloudSource: refreshingS3BillingWatcher{}},
		observers: []Observer{observer},
	}
	controller.pullWatchers()
	controller.pullWatchers()
	if observer.puts != 1 {
		t.Fatalf("expected one config publish across repeated pulls, got %d", observer.puts)
	}
	if observer.dels != 0 {
		t.Fatalf("expected no config deletions across repeated pulls, got %d", observer.dels)
	}
}
