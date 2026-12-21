package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadConfigDefaultsAndS3Env(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "billing_config.json")
	content := `{
		"source": {"type":"s3","format":"xlsx","s3":{"bucket":"reports","object_pattern":"daily/{date}.xlsx"}},
		"fields": {"list_cost":"amount"}
	}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("S3_ENDPOINT", "https://storage.example")
	t.Setenv("S3_REGION", "eu-west-1")
	t.Setenv("S3_ACCESS_KEY", "key")
	t.Setenv("S3_SECRET_KEY", "secret")
	cfg, domain, err := loadConfig(path)
	if err != nil {
		t.Fatalf("loadConfig() error = %v", err)
	}
	if domain != "billing" {
		t.Errorf("domain = %q, want billing", domain)
	}
	if cfg.CostSource != "billing" || cfg.AccountName != "billing" {
		t.Errorf("cost source/account = %q/%q", cfg.CostSource, cfg.AccountName)
	}
	if cfg.Timezone != "UTC" || cfg.RequestTimeoutDuration != defaultRequestTimeout {
		t.Errorf("timezone/timeout = %q/%v", cfg.Timezone, cfg.RequestTimeoutDuration)
	}
	if cfg.Source.S3 == nil || cfg.Source.S3.Endpoint != "https://storage.example" || cfg.Source.S3.Region != "eu-west-1" {
		t.Fatalf("s3 config = %+v", cfg.Source.S3)
	}
	if cfg.Source.S3.AccessKey != "key" || cfg.Source.S3.SecretKey != "secret" {
		t.Errorf("s3 creds not loaded from env")
	}
	if cfg.Source.S3.PathStyle == nil || !*cfg.Source.S3.PathStyle {
		t.Errorf("path_style default = %v, want true", cfg.Source.S3.PathStyle)
	}
	if cfg.Fields.ListCost != "amount" {
		t.Errorf("list_cost mapping = %q", cfg.Fields.ListCost)
	}
}

func TestLoadConfigRejectsInvalidFilenameAndUnknownField(t *testing.T) {
	dir := t.TempDir()
	badName := filepath.Join(dir, "billing.json")
	if err := os.WriteFile(badName, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadConfig(badName); err == nil {
		t.Fatal("loadConfig() expected filename error")
	}
	badField := filepath.Join(dir, "billing_config.json")
	if err := os.WriteFile(badField, []byte(`{"source":{"type":"file","file":{"path":"a.csv"}},"unknown":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := loadConfig(badField); err == nil {
		t.Fatal("loadConfig() expected unknown field error")
	}
}

func TestParseCSVAndAggregation(t *testing.T) {
	cfg := &Config{
		CostSource:       "cloud",
		AccountName:      "acct",
		DateLayouts:      []string{"2006-01-02"},
		TimezoneLocation: time.UTC,
		Filters:          Filters{ServiceIDs: []string{"svc-compute"}},
	}
	data := []byte("date,service_id,service_name,cost,credit,currency,account_id,billing_account_id\n" +
		"2026-12-21,svc-compute,Compute,10.5,-0.5,RUB,acct,a1\n" +
		"2026-12-21,svc-compute,Compute,4,-1,RUB,acct,a1\n" +
		"2026-12-21,svc-storage,Storage,5,0,RUB,acct,a1\n")
	docs, err := parseDocument(data, "report.csv", "auto", ",", nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := parseRows(docs[0], cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	if rows[0].BilledCost != 10 {
		t.Errorf("billed cost = %v, want 10", rows[0].BilledCost)
	}
	if rows[0].ServiceID != "svc-compute" {
		t.Errorf("service_id = %q", rows[0].ServiceID)
	}
}

func TestParseXLSX(t *testing.T) {
	data := buildTestXLSX(t)
	headers, rows, err := parseXLSX(data)
	if err != nil {
		t.Fatalf("parseXLSX() error = %v", err)
	}
	if len(headers) != 4 || headers[0] != "date" || headers[3] != "cost" {
		t.Fatalf("headers = %#v", headers)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0][0] != "2026-12-21" || rows[0][1] != "svc-compute" || rows[0][3] != "12.25" {
		t.Errorf("row0 = %#v", rows[0])
	}
	if rows[1][2] != "inline storage" {
		t.Errorf("row1 inline string = %q", rows[1][2])
	}
}

func TestParseDateExcelSerial(t *testing.T) {
	got, err := parseDateValue("46377", []string{"2006-01-02"}, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	if got.Format("2006-01-02") != "2026-12-21" {
		t.Errorf("excel serial date = %s, want 2026-12-21", got.Format("2006-01-02"))
	}
}

func TestParseNumberAmbiguityAndPrecision(t *testing.T) {
	cases := []struct {
		input   string
		want    float64
		wantErr bool
	}{
		{input: "0,125", want: 0.125},
		{input: "12,5", want: 12.5},
		{input: "1,234.56", want: 1234.56},
		{input: "1.234,56", want: 1234.56},
		{input: "1,234,567", want: 1234567},
		{input: "12,34,5", wantErr: true},
		{input: "NaN", wantErr: true},
		{input: "Inf", wantErr: true},
	}
	for _, tc := range cases {
		got, err := parseNumber(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseNumber(%q) error = nil, want error", tc.input)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseNumber(%q) error = %v", tc.input, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseNumber(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestMissingConfiguredHeaderDoesNotReadColumnZero(t *testing.T) {
	cfg := &Config{
		Fields:           FieldMapping{Credit: "missing_credit"},
		DateLayouts:      []string{"2006-01-02", "20060102"},
		TimezoneLocation: time.UTC,
	}
	doc := sourceDocument{
		Name:    "report.csv",
		Headers: []string{"date", "service_id", "cost"},
		Rows:    [][]string{{"20260101", "svc", "10"}},
	}
	rows, err := parseRows(doc, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].BilledCost != 10 {
		t.Fatalf("rows = %+v, want billed cost 10 without missing credit column", rows)
	}
}

func TestAWSEncodePathReservedCharacters(t *testing.T) {
	got := awsEncodePath("/bucket/a+b=c:d/report file.csv")
	want := "/bucket/a%2Bb%3Dc%3Ad/report%20file.csv"
	if got != want {
		t.Errorf("awsEncodePath() = %q, want %q", got, want)
	}
}

func TestExcelSerialNonUTCTimezone(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kathmandu")
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseDateValue("46377", []string{"2006-01-02"}, loc)
	if err != nil {
		t.Fatal(err)
	}
	if got.Format("2006-01-02") != "2026-12-21" {
		t.Errorf("date = %s, want 2026-12-21", got.Format("2006-01-02"))
	}
}

func buildTestXLSX(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	write("xl/workbook.xml", `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`)
	write("xl/_rels/workbook.xml.rels", `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`)
	write("xl/worksheets/sheet1.xml", `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c><c r="B1" t="s"><v>1</v></c><c r="C1" t="s"><v>2</v></c><c r="D1" t="s"><v>3</v></c></row><row r="2"><c r="A2" t="s"><v>4</v></c><c r="B2" t="s"><v>5</v></c><c r="C2" t="s"><v>6</v></c><c r="D2"><v>12.25</v></c></row><row r="3"><c r="A3" t="s"><v>4</v></c><c r="B3" t="s"><v>7</v></c><c r="C3" t="inlineStr"><is><t>inline storage</t></is></c><c r="D3"><v>3</v></c></row></sheetData></worksheet>`)
	write("xl/sharedStrings.xml", `<?xml version="1.0"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><si><t>date</t></si><si><t>service_id</t></si><si><t>service_name</t></si><si><t>cost</t></si><si><t>2026-12-21</t></si><si><t>svc-compute</t></si><si><t>Compute</t></si><si><t>svc-storage</t></si></sst>`)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
