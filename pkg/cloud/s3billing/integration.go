package s3billing

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/opencost/opencost/core/pkg/opencost"
	"github.com/opencost/opencost/pkg/cloud"
)

type CostConfiguration struct {
	Config
	ProviderName   string `json:"provider_name,omitempty"`
	IntegrationKey string `json:"integration_key,omitempty"`
}

func (c *CostConfiguration) Validate() error {
	if c == nil {
		return fmt.Errorf("s3billing: nil configuration")
	}
	_, err := c.normalizedCopy()
	return err
}

func (c *CostConfiguration) normalizedCopy() (*Config, error) {
	raw, err := json.Marshal(c.Config)
	if err != nil {
		return nil, fmt.Errorf("s3billing: marshal config: %w", err)
	}
	normalized := &Config{}
	if err := json.Unmarshal(raw, normalized); err != nil {
		return nil, fmt.Errorf("s3billing: copy config: %w", err)
	}
	provider := strings.TrimSpace(c.ProviderName)
	if provider == "" {
		provider = "Yandex"
	}
	domain := strings.ToLower(strings.ReplaceAll(provider, " ", "-"))
	if domain == "" {
		domain = "s3billing"
	}
	if err := normalized.normalize(domain); err != nil {
		return nil, err
	}
	return normalized, nil
}

func (c *CostConfiguration) Key() string {
	if c == nil {
		return ""
	}
	if key := strings.TrimSpace(c.IntegrationKey); key != "" {
		return key
	}
	provider := strings.TrimSpace(c.ProviderName)
	if provider == "" {
		provider = "yandex"
	}
	if c.Source.S3 != nil {
		return strings.Join([]string{strings.ToLower(provider), c.Source.S3.Bucket, strings.Trim(c.Source.S3.Prefix, "/")}, "/")
	}
	if c.Source.File != nil {
		return strings.Join([]string{strings.ToLower(provider), c.Source.File.Path}, "/")
	}
	return strings.ToLower(provider)
}

func (c *CostConfiguration) Provider() string {
	if c.ProviderName != "" {
		return c.ProviderName
	}
	return "Yandex"
}

func (c *CostConfiguration) Sanitize() cloud.Config {
	if c == nil {
		return nil
	}
	sanitized := *c
	sanitized.Config = c.Config
	if c.Source.S3 != nil {
		s3 := *c.Source.S3
		if s3.AccessKey != "" {
			s3.AccessKey = cloud.Redacted
		}
		if s3.SecretKey != "" {
			s3.SecretKey = cloud.Redacted
		}
		if s3.SessionToken != "" {
			s3.SessionToken = cloud.Redacted
		}
		sanitized.Source.S3 = &s3
	}
	if c.Source.File != nil {
		file := *c.Source.File
		sanitized.Source.File = &file
	}
	return &sanitized
}

func (c *CostConfiguration) Equals(config cloud.Config) bool {
	if c == nil || config == nil {
		return c == nil && config == nil
	}
	that, ok := config.(*CostConfiguration)
	if !ok {
		return false
	}
	left, err := json.Marshal(c)
	if err != nil {
		return false
	}
	right, err := json.Marshal(that)
	if err != nil {
		return false
	}
	return bytes.Equal(left, right)
}

type CloudCostIntegration struct {
	Configuration    *CostConfiguration
	ConnectionStatus cloud.ConnectionStatus
}

func (ci *CloudCostIntegration) GetCloudCost(start, end time.Time) (*opencost.CloudCostSetRange, error) {
	if ci == nil || ci.Configuration == nil {
		return nil, fmt.Errorf("s3billing: missing integration configuration")
	}
	start = start.UTC()
	end = end.UTC()
	if !end.After(start) {
		return nil, fmt.Errorf("s3billing: end must be after start")
	}
	cfg, err := ci.Configuration.normalizedCopy()
	if err != nil {
		ci.ConnectionStatus = cloud.FailedConnection
		return nil, fmt.Errorf("s3billing: invalid configuration: %w", err)
	}
	source, err := newDocumentSource(cfg)
	if err != nil {
		ci.ConnectionStatus = cloud.FailedConnection
		return nil, fmt.Errorf("s3billing: create source: %w", err)
	}
	ccsr, err := opencost.NewCloudCostSetRange(start, end, opencost.AccumulateOptionDay, ci.Configuration.Key())
	if err != nil {
		return nil, err
	}
	provider := ci.Configuration.Provider()
	nodeNames := loadNodeResourceNames(context.Background())
	aggregates := make(map[string]*opencost.CloudCost)
	err = source.EachDocument(context.Background(), start, end, func(doc sourceDocument) error {
		rows, err := parseRows(doc, cfg)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if !matchesCloudCostFilters(cfg, row) {
				continue
			}
			rowDate := row.Date.UTC()
			if rowDate.Before(start) || !rowDate.Before(end) {
				continue
			}
			dayStart := time.Date(rowDate.Year(), rowDate.Month(), rowDate.Day(), 0, 0, 0, 0, time.UTC)
			dayEnd := dayStart.Add(24 * time.Hour)
			cc := cloudCostFromRow(provider, cfg, row, dayStart, dayEnd, nodeNames)
			key := cloudCostAggregateKey(cc)
			if existing, ok := aggregates[key]; ok {
				existing.ListCost.Cost += cc.ListCost.Cost
				existing.NetCost.Cost += cc.NetCost.Cost
				existing.AmortizedNetCost.Cost += cc.AmortizedNetCost.Cost
				existing.InvoicedCost.Cost += cc.InvoicedCost.Cost
				existing.AmortizedCost.Cost += cc.AmortizedCost.Cost
				continue
			}
			aggregates[key] = cc
		}
		return nil
	})
	if err != nil {
		ci.ConnectionStatus = cloud.FailedConnection
		return nil, fmt.Errorf("s3billing: read documents: %w", err)
	}
	for _, cc := range aggregates {
		if cc.ListCost.Cost == 0 && cc.NetCost.Cost == 0 {
			continue
		}
		ccsr.LoadCloudCost(cc)
	}
	ci.ConnectionStatus = cloud.SuccessfulConnection
	return ccsr, nil
}

func cloudCostAggregateKey(cc *opencost.CloudCost) string {
	p := cc.Properties
	labelKeys := make([]string, 0, len(p.Labels))
	for key := range p.Labels {
		labelKeys = append(labelKeys, key)
	}
	sort.Strings(labelKeys)
	labels := make([]string, 0, len(labelKeys))
	for _, key := range labelKeys {
		labels = append(labels, key+"="+p.Labels[key])
	}
	return strings.Join([]string{
		cc.Window.Start().UTC().Format("2006-01-02"),
		p.ProviderID,
		p.Provider,
		p.AccountID,
		p.AccountName,
		p.InvoiceEntityID,
		p.InvoiceEntityName,
		p.RegionID,
		p.AvailabilityZone,
		p.Service,
		p.Category,
		strings.Join(labels, ","),
	}, "\x00")
}

func (ci *CloudCostIntegration) GetStatus() cloud.ConnectionStatus {
	if ci.ConnectionStatus.String() == "" {
		ci.ConnectionStatus = cloud.InitialStatus
	}
	return ci.ConnectionStatus
}

func (ci *CloudCostIntegration) RefreshStatus() cloud.ConnectionStatus {
	return ci.GetStatus()
}

func matchesCloudCostFilters(cfg *Config, row costRow) bool {
	f := cfg.Filters
	if len(f.AccountIDs) > 0 && !stringInSlice(row.AccountID, f.AccountIDs) {
		return false
	}
	if len(f.CloudIDs) > 0 && !stringInSlice(row.CloudID, f.CloudIDs) {
		return false
	}
	if len(f.FolderIDs) > 0 && !stringInSlice(row.FolderID, f.FolderIDs) {
		return false
	}
	if len(f.ServiceIDs) > 0 && !stringInSlice(row.ServiceID, f.ServiceIDs) {
		return false
	}
	return true
}

func cloudCostFromRow(provider string, cfg *Config, row costRow, start, end time.Time, nodeNames map[string]string) *opencost.CloudCost {
	service := firstNonEmptyValue(row.ServiceName, row.ServiceID, row.Description, "Unallocated")
	accountID := firstNonEmptyValue(row.AccountID, row.CloudID)
	accountName := firstNonEmptyValue(row.AccountName, cfg.AccountName)
	labels := opencost.CloudCostLabels{
		"service_id":  row.ServiceID,
		"cloud_id":    row.CloudID,
		"cloud_name":  row.CloudName,
		"folder_id":   row.FolderID,
		"folder_name": row.FolderName,
		"sku_id":      row.SKUID,
		"sku_name":    row.SKUName,
	}
	resourceName := ""
	if row.ResourceID != "" && nodeNames != nil {
		if nodeName, ok := nodeNames[row.ResourceID]; ok {
			resourceName = nodeName
			labels["resource_id"] = row.ResourceID
			labels["resource_name"] = nodeName
		}
	}
	providerID := firstNonEmptyValue(row.SKUID, row.ServiceID, service)
	if cfg.ResourceNameAsProviderID && resourceName != "" {
		providerID = resourceName
	}
	for _, key := range []string{"service_id", "cloud_id", "cloud_name", "folder_id", "folder_name", "sku_id", "sku_name", "resource_id", "resource_name"} {
		if labels[key] == "" {
			delete(labels, key)
		}
	}
	props := &opencost.CloudCostProperties{
		ProviderID:        providerID,
		Provider:          provider,
		AccountID:         accountID,
		AccountName:       accountName,
		InvoiceEntityID:   accountID,
		InvoiceEntityName: accountName,
		RegionID:          row.Zone,
		AvailabilityZone:  row.Zone,
		Service:           service,
		Category:          cloudCostCategory(service, row.ChargeCategory),
		Labels:            labels,
	}
	listCost := row.ListCost
	netCost := row.BilledCost
	return &opencost.CloudCost{
		Properties: props,
		Window:     opencost.NewWindow(&start, &end),
		ListCost: opencost.CostMetric{
			Cost: listCost,
		},
		NetCost: opencost.CostMetric{
			Cost: netCost,
		},
		AmortizedNetCost: opencost.CostMetric{
			Cost: netCost,
		},
		InvoicedCost: opencost.CostMetric{
			Cost: netCost,
		},
		AmortizedCost: opencost.CostMetric{
			Cost: listCost,
		},
	}
}

func cloudCostCategory(service, chargeCategory string) string {
	lower := strings.ToLower(service + " " + chargeCategory)
	switch {
	case strings.Contains(lower, "compute"), strings.Contains(lower, "gpu"), strings.Contains(lower, "cpu"):
		return opencost.CloudCostVirtualMachineCategory
	case strings.Contains(lower, "storage"), strings.Contains(lower, "disk"), strings.Contains(lower, "snapshot"):
		return opencost.CloudCostDiskCategory
	case strings.Contains(lower, "network"), strings.Contains(lower, "bandwidth"), strings.Contains(lower, "address"):
		return opencost.CloudCostNetworkCategory
	case strings.Contains(lower, "kubernetes"), strings.Contains(lower, "container"):
		return opencost.CloudCostClusterManagementCategory
	default:
		return opencost.CloudCostOtherCategory
	}
}

func firstNonEmptyValue(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
