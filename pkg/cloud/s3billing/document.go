package s3billing

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

type sourceDocument struct {
	Name         string
	Headers      []string
	Rows         [][]string
	FallbackDate *time.Time
}

func parseDocument(data []byte, name, format, delimiter string, fallbackDate *time.Time) ([]sourceDocument, error) {
	if len(data) > maxDocumentBytes {
		return nil, fmt.Errorf("document exceeds size limit")
	}
	resolved := format
	if resolved == "" || resolved == "auto" {
		switch strings.ToLower(path.Ext(name)) {
		case ".xlsx":
			resolved = "xlsx"
		case ".tsv":
			resolved = "csv"
			if delimiter == "" || delimiter == "," {
				delimiter = "\t"
			}
		default:
			resolved = "csv"
		}
	}
	var (
		headers []string
		rows    [][]string
		err     error
	)
	switch resolved {
	case "csv":
		headers, rows, err = parseCSV(data, delimiter)
	case "xlsx":
		headers, rows, err = parseXLSX(data)
	default:
		return nil, fmt.Errorf("unsupported document format %q", resolved)
	}
	if err != nil {
		return nil, err
	}
	if len(headers) == 0 {
		return nil, fmt.Errorf("document %s has no header row", name)
	}
	return []sourceDocument{{
		Name:         name,
		Headers:      headers,
		Rows:         rows,
		FallbackDate: fallbackDate,
	}}, nil
}

func parseCSV(data []byte, delimiter string) ([]string, [][]string, error) {
	comma := ','
	if delimiter != "" {
		runes := []rune(delimiter)
		if len(runes) != 1 {
			return nil, nil, fmt.Errorf("CSV delimiter must be one character, got %q", delimiter)
		}
		comma = runes[0]
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.Comma = comma
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true
	reader.TrimLeadingSpace = true
	all := make([][]string, 0)
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, fmt.Errorf("parse CSV: %w", err)
		}
		if len(record) == 0 || allEmpty(record) {
			continue
		}
		all = append(all, record)
	}
	if len(all) == 0 {
		return nil, nil, nil
	}
	headers := make([]string, len(all[0]))
	for i, h := range all[0] {
		headers[i] = strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))
	}
	return headers, all[1:], nil
}

func allEmpty(row []string) bool {
	for _, value := range row {
		if strings.TrimSpace(value) != "" {
			return false
		}
	}
	return true
}

type xlsxSharedStrings struct {
	Items []xlsxStringItem `xml:"si"`
}

type xlsxStringItem struct {
	Text string `xml:"t"`
	Runs []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}

type xlsxWorksheet struct {
	Rows []xlsxRow `xml:"sheetData>row"`
}

type xlsxRow struct {
	Cells []xlsxCell `xml:"c"`
}

type xlsxCell struct {
	Ref       string `xml:"r,attr"`
	Type      string `xml:"t,attr"`
	Value     string `xml:"v"`
	InlineStr struct {
		Text string `xml:"t"`
		Runs []struct {
			Text string `xml:"t"`
		} `xml:"r"`
	} `xml:"is"`
}

func parseXLSX(data []byte) ([]string, [][]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, fmt.Errorf("open XLSX: %w", err)
	}
	files := make(map[string]*zip.File, len(zr.File))
	worksheetNames := make([]string, 0)
	var totalUncompressed uint64
	for _, f := range zr.File {
		totalUncompressed += f.UncompressedSize64
		if totalUncompressed > maxZipTotalBytes {
			return nil, nil, fmt.Errorf("XLSX archive exceeds size limit")
		}
		files[f.Name] = f
		if strings.HasPrefix(f.Name, "xl/worksheets/") && strings.HasSuffix(f.Name, ".xml") {
			worksheetNames = append(worksheetNames, f.Name)
		}
	}
	if len(worksheetNames) == 0 {
		return nil, nil, fmt.Errorf("XLSX has no worksheet")
	}
	sort.Strings(worksheetNames)
	sheetPath := worksheetNames[0]
	if workbook, ok := files["xl/workbook.xml"]; ok {
		if sheet := firstWorksheetPath(workbook, files); sheet != "" {
			sheetPath = sheet
		}
	}

	shared := make([]string, 0)
	if f, ok := files["xl/sharedStrings.xml"]; ok {
		raw, err := readZipFile(f)
		if err != nil {
			return nil, nil, err
		}
		var sst xlsxSharedStrings
		if err := xml.Unmarshal(raw, &sst); err != nil {
			return nil, nil, fmt.Errorf("parse XLSX shared strings: %w", err)
		}
		for _, item := range sst.Items {
			var b strings.Builder
			b.WriteString(item.Text)
			for _, run := range item.Runs {
				b.WriteString(run.Text)
			}
			shared = append(shared, b.String())
		}
	}

	raw, err := readZipFile(files[sheetPath])
	if err != nil {
		return nil, nil, err
	}
	var ws xlsxWorksheet
	if err := xml.Unmarshal(raw, &ws); err != nil {
		return nil, nil, fmt.Errorf("parse XLSX worksheet %s: %w", sheetPath, err)
	}

	table := make([][]string, 0, len(ws.Rows))
	for _, row := range ws.Rows {
		values := make(map[int]string)
		rowMax := 0
		for i, cell := range row.Cells {
			col := i
			if cell.Ref != "" {
				idx, ok := columnIndex(cell.Ref)
				if !ok || idx >= maxXLSXColumns {
					return nil, nil, fmt.Errorf("XLSX worksheet %s has invalid cell reference %q", sheetPath, cell.Ref)
				}
				col = idx
			}
			if col >= maxXLSXColumns {
				return nil, nil, fmt.Errorf("XLSX worksheet %s exceeds column limit", sheetPath)
			}
			value := cellValue(cell, shared)
			values[col] = value
			if col+1 > rowMax {
				rowMax = col + 1
			}
		}
		if len(values) == 0 {
			continue
		}
		record := make([]string, rowMax)
		for col, value := range values {
			record[col] = value
		}
		if !allEmpty(record) {
			table = append(table, record)
		}
	}
	if len(table) == 0 {
		return nil, nil, nil
	}
	headers := table[0]
	for i := range headers {
		headers[i] = strings.TrimSpace(headers[i])
	}
	return headers, table[1:], nil
}

const (
	maxDocumentBytes = 64 << 20
	maxZipEntryBytes = 32 << 20
	maxZipTotalBytes = 128 << 20
	maxXLSXColumns   = 16384
)

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxZipEntryBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxZipEntryBytes {
		return nil, fmt.Errorf("XLSX entry %s exceeds size limit", f.Name)
	}
	return data, nil
}

func firstWorksheetPath(workbook *zip.File, files map[string]*zip.File) string {
	raw, err := readZipFile(workbook)
	if err != nil {
		return ""
	}
	relID := ""
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	for {
		token, err := decoder.Token()
		if err != nil {
			break
		}
		start, ok := token.(xml.StartElement)
		if !ok || start.Name.Local != "sheet" {
			continue
		}
		for _, attr := range start.Attr {
			if attr.Name.Local == "id" {
				relID = attr.Value
				break
			}
		}
		break
	}
	if relID == "" {
		return ""
	}
	relsFile, ok := files["xl/_rels/workbook.xml.rels"]
	if !ok {
		return ""
	}
	rawRels, err := readZipFile(relsFile)
	if err != nil {
		return ""
	}
	var rels struct {
		Relationships []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := xml.Unmarshal(rawRels, &rels); err != nil {
		return ""
	}
	for _, rel := range rels.Relationships {
		if rel.ID != relID {
			continue
		}
		target := strings.TrimPrefix(rel.Target, "/")
		if !strings.HasPrefix(target, "xl/") {
			target = path.Join("xl", target)
		}
		if _, ok := files[target]; ok {
			return target
		}
	}
	return ""
}

func columnIndex(ref string) (int, bool) {
	col := 0
	letters := 0
	for _, r := range ref {
		if r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		if r >= 'A' && r <= 'Z' {
			col = col*26 + int(r-'A'+1)
			letters++
			continue
		}
		break
	}
	if letters == 0 {
		return 0, false
	}
	return col - 1, true
}

func cellValue(cell xlsxCell, shared []string) string {
	switch cell.Type {
	case "s":
		idx, err := strconv.Atoi(strings.TrimSpace(cell.Value))
		if err == nil && idx >= 0 && idx < len(shared) {
			return shared[idx]
		}
		return ""
	case "inlineStr":
		var b strings.Builder
		b.WriteString(cell.InlineStr.Text)
		for _, run := range cell.InlineStr.Runs {
			b.WriteString(run.Text)
		}
		return b.String()
	case "str":
		return cell.Value
	case "b":
		if strings.TrimSpace(cell.Value) == "1" {
			return "true"
		}
		return "false"
	default:
		return cell.Value
	}
}

type columnMap map[string]int

func (c columnMap) lookup(configured string, aliases ...string) int {
	if configured != "" {
		if idx, ok := c[strings.ToLower(strings.TrimSpace(configured))]; ok {
			return idx
		}
		return -1
	}
	for _, alias := range aliases {
		if idx, ok := c[strings.ToLower(alias)]; ok {
			return idx
		}
	}
	return -1
}

func newColumnMap(headers []string) columnMap {
	m := make(columnMap, len(headers))
	for i, h := range headers {
		key := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))
		if key == "" {
			continue
		}
		if _, exists := m[key]; !exists {
			m[key] = i
		}
	}
	return m
}

type resolvedColumns struct {
	date           int
	serviceID      int
	serviceName    int
	listCost       int
	billedCost     int
	credit         int
	currency       int
	accountID      int
	accountName    int
	cloudID        int
	cloudName      int
	folderID       int
	folderName     int
	resourceID     int
	resourceName   int
	resourceType   int
	skuID          int
	skuName        int
	description    int
	chargeCategory int
	zone           int
	usageQuantity  int
	usageUnit      int
}

func resolveColumns(m columnMap, f FieldMapping) resolvedColumns {
	return resolvedColumns{
		date:           m.lookup(f.Date, "date", "billing_date", "usage_date", "start_date", "timestamp"),
		serviceID:      m.lookup(f.ServiceID, "service_id", "service", "service_code", "product_code"),
		serviceName:    m.lookup(f.ServiceName, "service_name", "service", "product", "product_name"),
		listCost:       m.lookup(f.ListCost, "list_cost", "cost", "amount", "gross_cost", "unblended_cost"),
		billedCost:     m.lookup(f.BilledCost, "billed_cost", "billed", "net_cost", "total_cost"),
		credit:         m.lookup(f.Credit, "credit", "credits", "discount", "discounts"),
		currency:       m.lookup(f.Currency, "currency", "currency_code"),
		accountID:      m.lookup(f.AccountID, "account_id", "billing_account_id", "payer_account_id"),
		accountName:    m.lookup(f.AccountName, "billing_account_name", "account_name", "payer_account_name"),
		cloudID:        m.lookup(f.CloudID, "cloud_id", "provider_account_id"),
		cloudName:      m.lookup(f.CloudName, "cloud_name", "provider_account_name"),
		folderID:       m.lookup(f.FolderID, "folder_id", "project_id", "tenant_id"),
		folderName:     m.lookup(f.FolderName, "folder_name", "project_name", "tenant_name"),
		resourceID:     m.lookup(f.ResourceID, "resource_id", "resource"),
		resourceName:   m.lookup(f.ResourceName, "resource_name", "resource"),
		resourceType:   m.lookup(f.ResourceType, "resource_type", "resource_kind"),
		skuID:          m.lookup(f.SKUID, "sku_id", "sku"),
		skuName:        m.lookup(f.SKUName, "sku_name", "sku_description"),
		description:    m.lookup(f.Description, "description", "charge_description", "line_item_description"),
		chargeCategory: m.lookup(f.ChargeCategory, "charge_category", "charge_type", "record_type"),
		zone:           m.lookup(f.Zone, "zone", "region", "availability_zone", "location"),
		usageQuantity:  m.lookup(f.UsageQuantity, "usage_quantity", "quantity", "usage_amount"),
		usageUnit:      m.lookup(f.UsageUnit, "usage_unit", "unit"),
	}
}

func cellAt(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

type costRow struct {
	Date           time.Time
	ServiceID      string
	ServiceName    string
	ListCost       float64
	BilledCost     float64
	Currency       string
	AccountID      string
	AccountName    string
	CloudID        string
	CloudName      string
	FolderID       string
	FolderName     string
	ResourceID     string
	ResourceName   string
	ResourceType   string
	SKUID          string
	SKUName        string
	Description    string
	ChargeCategory string
	Zone           string
	UsageQuantity  float64
	UsageUnit      string
}

func parseRows(doc sourceDocument, cfg *Config) ([]costRow, error) {
	cols := resolveColumns(newColumnMap(doc.Headers), cfg.Fields)
	if cols.date < 0 && doc.FallbackDate == nil {
		return nil, fmt.Errorf("document %s has no date column", doc.Name)
	}
	if cols.listCost < 0 && cols.billedCost < 0 {
		return nil, fmt.Errorf("document %s has no cost column", doc.Name)
	}
	if cols.serviceID < 0 && cols.serviceName < 0 {
		return nil, fmt.Errorf("document %s has no service_id or service_name column", doc.Name)
	}

	rows := make([]costRow, 0, len(doc.Rows))
	for i, raw := range doc.Rows {
		rowNumber := i + 2
		row := costRow{
			ServiceID:      cellAt(raw, cols.serviceID),
			ServiceName:    cellAt(raw, cols.serviceName),
			Currency:       strings.ToUpper(cellAt(raw, cols.currency)),
			AccountID:      cellAt(raw, cols.accountID),
			AccountName:    cellAt(raw, cols.accountName),
			CloudID:        cellAt(raw, cols.cloudID),
			CloudName:      cellAt(raw, cols.cloudName),
			FolderID:       cellAt(raw, cols.folderID),
			FolderName:     cellAt(raw, cols.folderName),
			ResourceID:     cellAt(raw, cols.resourceID),
			ResourceName:   cellAt(raw, cols.resourceName),
			ResourceType:   cellAt(raw, cols.resourceType),
			SKUID:          cellAt(raw, cols.skuID),
			SKUName:        cellAt(raw, cols.skuName),
			Description:    cellAt(raw, cols.description),
			ChargeCategory: cellAt(raw, cols.chargeCategory),
			Zone:           cellAt(raw, cols.zone),
			UsageUnit:      cellAt(raw, cols.usageUnit),
		}
		if row.ServiceID == "" {
			row.ServiceID = row.ServiceName
		}
		if row.ServiceName == "" {
			row.ServiceName = row.ServiceID
		}
		if row.ServiceID == "" && row.ServiceName == "" {
			continue
		}
		if row.Description == "" {
			row.Description = row.ServiceName
		}
		if row.ChargeCategory == "" {
			row.ChargeCategory = "Usage"
		}

		dateValue := cellAt(raw, cols.date)
		if dateValue != "" {
			parsed, err := parseDateValue(dateValue, cfg.DateLayouts, cfg.dateLocation())
			if err != nil {
				return nil, fmt.Errorf("document %s row %d: %w", doc.Name, rowNumber, err)
			}
			row.Date = parsed
		} else if doc.FallbackDate != nil {
			row.Date = doc.FallbackDate.In(cfg.dateLocation())
		} else {
			continue
		}

		var err error
		if cols.listCost >= 0 {
			row.ListCost, err = parseNumber(cellAt(raw, cols.listCost))
			if err != nil {
				return nil, fmt.Errorf("document %s row %d: invalid list cost: %w", doc.Name, rowNumber, err)
			}
		}
		if cols.billedCost >= 0 && cellAt(raw, cols.billedCost) != "" {
			row.BilledCost, err = parseNumber(cellAt(raw, cols.billedCost))
			if err != nil {
				return nil, fmt.Errorf("document %s row %d: invalid billed cost: %w", doc.Name, rowNumber, err)
			}
		} else {
			credit := 0.0
			if cols.credit >= 0 {
				credit, err = parseNumber(cellAt(raw, cols.credit))
				if err != nil {
					return nil, fmt.Errorf("document %s row %d: invalid credit: %w", doc.Name, rowNumber, err)
				}
			}
			row.BilledCost = row.ListCost + credit
		}
		if cols.usageQuantity >= 0 {
			row.UsageQuantity, err = parseNumber(cellAt(raw, cols.usageQuantity))
			if err != nil {
				return nil, fmt.Errorf("document %s row %d: invalid usage quantity: %w", doc.Name, rowNumber, err)
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func parseDateValue(value string, layouts []string, loc *time.Location) (time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}, fmt.Errorf("empty date")
	}
	for _, layout := range layouts {
		if parsed, err := time.ParseInLocation(layout, value, loc); err == nil {
			return parsed, nil
		}
	}
	if serial, err := strconv.ParseFloat(value, 64); err == nil && serial > 0 && serial < 2958466 {
		return excelDate(serial, loc), nil
	}
	return time.Time{}, fmt.Errorf("cannot parse date %q", value)
}

func excelDate(serial float64, loc *time.Location) time.Time {
	days := int(serial)
	baseUTC := time.Date(1899, 12, 30, 0, 0, 0, 0, time.UTC).AddDate(0, 0, days)
	year, month, day := baseUTC.Date()
	result := time.Date(year, month, day, 0, 0, 0, 0, loc)
	fraction := serial - float64(days)
	if fraction > 0 {
		result = result.Add(time.Duration(fraction * float64(24*time.Hour)))
	}
	return result
}

func parseNumber(value string) (float64, error) {
	value = strings.TrimSpace(value)
	if value == "" || value == "-" {
		return 0, nil
	}
	negative := false
	if strings.HasPrefix(value, "(") && strings.HasSuffix(value, ")") {
		negative = true
		value = strings.TrimSpace(value[1 : len(value)-1])
	}
	replacer := strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "", "$", "", "€", "", "£", "", "¥", "", "₽", "")
	value = replacer.Replace(value)
	switch {
	case strings.Contains(value, ".") && strings.Contains(value, ","):
		lastDot := strings.LastIndex(value, ".")
		lastComma := strings.LastIndex(value, ",")
		if lastComma > lastDot {
			value = strings.ReplaceAll(value, ".", "")
			value = strings.ReplaceAll(value, ",", ".")
		} else {
			value = strings.ReplaceAll(value, ",", "")
		}
	case strings.Contains(value, ","):
		parts := strings.Split(value, ",")
		if len(parts) == 2 && len(parts[1]) > 0 && (len(parts[1]) != 3 || parts[0] == "0") {
			value = parts[0] + "." + parts[1]
		} else if isThousandsGrouping(parts) {
			value = strings.Join(parts, "")
		} else {
			return 0, fmt.Errorf("ambiguous number %q", value)
		}
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil || parsed != parsed || parsed > 1e308 || parsed < -1e308 {
		return 0, fmt.Errorf("invalid number %q", value)
	}
	if negative {
		parsed = -parsed
	}
	return parsed, nil
}

func isThousandsGrouping(parts []string) bool {
	if len(parts) < 2 || len(parts[0]) == 0 || len(parts[0]) > 3 {
		return false
	}
	for _, part := range parts[1:] {
		if len(part) != 3 {
			return false
		}
	}
	return true
}
