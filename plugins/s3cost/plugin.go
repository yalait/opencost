package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	pb "github.com/opencost/opencost/core/pkg/model/pb"
	"github.com/opencost/opencost/core/pkg/opencost"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const pluginVersion = "v1"

type S3CostPlugin struct {
	config *Config
	domain string
	source documentSource
}

func newS3CostPlugin(cfg *Config, domain string) (*S3CostPlugin, error) {
	source, err := newDocumentSource(cfg)
	if err != nil {
		return nil, err
	}
	return &S3CostPlugin{config: cfg, domain: domain, source: source}, nil
}

func (p *S3CostPlugin) GetCustomCosts(req *pb.CustomCostRequest) []*pb.CustomCostResponse {
	if req == nil || req.GetStart() == nil || req.GetEnd() == nil {
		return []*pb.CustomCostResponse{errorResponse("request start and end timestamps are required")}
	}
	start := req.GetStart().AsTime().UTC()
	end := req.GetEnd().AsTime().UTC()
	if !end.After(start) {
		return []*pb.CustomCostResponse{errorResponse("request end must be after start")}
	}
	resolution := time.Duration(0)
	if req.GetResolution() != nil {
		resolution = req.GetResolution().AsDuration()
	}
	if resolution < time.Minute || resolution%time.Minute != 0 {
		return []*pb.CustomCostResponse{errorResponse("resolution must be a positive multiple of one minute")}
	}
	windows := fullWindows(start, end, resolution)
	if len(windows) == 0 {
		response := p.newResponse(start, end)
		response.Metadata["granularity"] = "daily"
		response.Metadata["note"] = "no complete resolution windows in request range"
		return []*pb.CustomCostResponse{response}
	}
	if resolution < 24*time.Hour {
		responses := make([]*pb.CustomCostResponse, 0, len(windows))
		for _, window := range windows {
			response := p.newResponse(window.Start().UTC(), window.End().UTC())
			response.Metadata["granularity"] = "daily"
			responses = append(responses, response)
		}
		return responses
	}
	responses := make([]*pb.CustomCostResponse, 0, len(windows))
	states := make(map[int64]*windowState, len(windows))
	for _, window := range windows {
		ws := window.Start().UTC()
		we := window.End().UTC()
		response := p.newResponse(ws, we)
		responses = append(responses, response)
		states[ws.Unix()] = &windowState{
			start:      ws,
			end:        we,
			response:   response,
			aggregates: make(map[aggregateKey]*aggregateValue),
			currencies: make(map[string]struct{}),
		}
	}
	err := p.source.EachDocument(context.Background(), start, end, func(doc sourceDocument) error {
		rows, err := parseRows(doc, p.config)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if !p.matchesFilters(row) {
				continue
			}
			rowDate := row.Date.UTC()
			state := states[rowDate.Truncate(24*time.Hour).Unix()]
			if state == nil || rowDate.Before(state.start) || !rowDate.Before(state.end) {
				continue
			}
			state.add(row)
		}
		return nil
	})
	if err != nil {
		return []*pb.CustomCostResponse{errorResponse(err.Error())}
	}
	for _, state := range states {
		if err := p.finalizeWindow(state); err != nil {
			state.response.Errors = []string{err.Error()}
		}
	}
	return responses
}

type windowState struct {
	start      time.Time
	end        time.Time
	response   *pb.CustomCostResponse
	aggregates map[aggregateKey]*aggregateValue
	currencies map[string]struct{}
}

func (s *windowState) add(row costRow) {
	key := aggregateKey{
		serviceID:      row.ServiceID,
		serviceName:    row.ServiceName,
		accountID:      row.AccountID,
		cloudID:        row.CloudID,
		folderID:       row.FolderID,
		resourceID:     row.ResourceID,
		resourceName:   row.ResourceName,
		resourceType:   row.ResourceType,
		skuID:          row.SKUID,
		skuName:        row.SKUName,
		description:    row.Description,
		chargeCategory: row.ChargeCategory,
		zone:           row.Zone,
		usageUnit:      row.UsageUnit,
	}
	agg := s.aggregates[key]
	if agg == nil {
		agg = &aggregateValue{}
		s.aggregates[key] = agg
	}
	agg.listCost += row.ListCost
	agg.billedCost += row.BilledCost
	agg.usageQuantity += row.UsageQuantity
	if row.Currency != "" {
		agg.currency = row.Currency
		s.currencies[row.Currency] = struct{}{}
	}
}

func fullWindows(start, end time.Time, resolution time.Duration) []opencost.Window {
	start = start.UTC()
	end = end.UTC()
	alignedStart := opencost.RoundBack(start, resolution)
	if alignedStart.Before(start) {
		alignedStart = alignedStart.Add(resolution)
	}
	alignedEnd := opencost.RoundBack(end, resolution)
	windows := make([]opencost.Window, 0)
	for current := alignedStart; !current.Add(resolution).After(alignedEnd); current = current.Add(resolution) {
		ws := current
		we := current.Add(resolution)
		windows = append(windows, opencost.NewWindow(&ws, &we))
	}
	return windows
}

func (p *S3CostPlugin) newResponse(start, end time.Time) *pb.CustomCostResponse {
	return &pb.CustomCostResponse{
		Metadata: map[string]string{
			"plugin": p.domain,
			"source": p.config.Source.Type,
		},
		CostSource: p.config.CostSource,
		Domain:     p.domain,
		Version:    pluginVersion,
		Start:      timestamppb.New(start),
		End:        timestamppb.New(end),
	}
}

func (p *S3CostPlugin) matchesFilters(row costRow) bool {
	f := p.config.Filters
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

type aggregateKey struct {
	serviceID      string
	serviceName    string
	accountID      string
	cloudID        string
	folderID       string
	resourceID     string
	resourceName   string
	resourceType   string
	skuID          string
	skuName        string
	description    string
	chargeCategory string
	zone           string
	usageUnit      string
}

type aggregateValue struct {
	listCost      float64
	billedCost    float64
	usageQuantity float64
	currency      string
}

func (p *S3CostPlugin) finalizeWindow(state *windowState) error {
	response := state.response
	start := state.start
	end := state.end
	aggregates := state.aggregates
	currencies := state.currencies
	if p.config.Currency != "" {
		for code := range currencies {
			if code != p.config.Currency {
				return fmt.Errorf("currency %s conflicts with configured currency %s", code, p.config.Currency)
			}
		}
	}
	if len(currencies) > 1 {
		return fmt.Errorf("document contains multiple currencies: %s", strings.Join(sortedKeys(currencies), ", "))
	}
	currency := p.config.Currency
	if currency == "" {
		if len(currencies) == 1 {
			for code := range currencies {
				currency = code
			}
		} else {
			currency = "USD"
		}
	}
	response.Currency = currency
	response.Metadata["granularity"] = "daily"
	if len(aggregates) == 0 {
		return nil
	}

	keys := make([]aggregateKey, 0, len(aggregates))
	for key := range aggregates {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		return keyString(keys[i]) < keyString(keys[j])
	})
	for _, key := range keys {
		agg := aggregates[key]
		if agg.listCost == 0 && agg.billedCost == 0 {
			continue
		}
		name := key.serviceName
		if name == "" {
			name = key.serviceID
		}
		id := stableID(p.domain, keyString(key), start, end)
		labels := map[string]string{
			"service_id":   key.serviceID,
			"service_name": key.serviceName,
		}
		if key.accountID != "" {
			labels["account_id"] = key.accountID
		}
		if key.cloudID != "" {
			labels["cloud_id"] = key.cloudID
		}
		if key.folderID != "" {
			labels["folder_id"] = key.folderID
		}
		if key.resourceID != "" {
			labels["resource_id"] = key.resourceID
		}
		if key.skuID != "" {
			labels["sku_id"] = key.skuID
		}
		if key.skuName != "" {
			labels["sku_name"] = key.skuName
		}
		response.Costs = append(response.Costs, &pb.CustomCost{
			Metadata: map[string]string{
				"service_id":   key.serviceID,
				"service_name": key.serviceName,
				"account_id":   key.accountID,
				"cloud_id":     key.cloudID,
				"folder_id":    key.folderID,
			},
			Zone:           key.zone,
			AccountName:    p.config.AccountName,
			ChargeCategory: key.chargeCategory,
			Description:    key.description,
			ResourceName:   firstNonEmpty(key.resourceName, name),
			ResourceType:   firstNonEmpty(key.resourceType, "service"),
			Id:             id,
			ProviderId:     firstNonEmpty(key.resourceID, key.serviceID, key.serviceName),
			BilledCost:     float32(agg.billedCost),
			ListCost:       float32(agg.listCost),
			UsageQuantity:  float32(agg.usageQuantity),
			UsageUnit:      key.usageUnit,
			Labels:         labels,
		})
	}
	return nil
}

func keyString(key aggregateKey) string {
	return strings.Join([]string{
		key.serviceID,
		key.serviceName,
		key.accountID,
		key.cloudID,
		key.folderID,
		key.resourceID,
		key.resourceName,
		key.resourceType,
		key.skuID,
		key.skuName,
		key.description,
		key.chargeCategory,
		key.zone,
		key.usageUnit,
	}, "\x00")
}

func stableID(domain, key string, start, end time.Time) string {
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("%s/%s/%s/%s", domain, start.UTC().Format("2006-01-02"), end.UTC().Format("2006-01-02"), hex.EncodeToString(sum[:8]))
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func sortedKeys(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func errorResponse(message string) *pb.CustomCostResponse {
	return &pb.CustomCostResponse{Errors: []string{message}}
}
