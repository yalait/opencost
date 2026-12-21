# s3cost OpenCost plugin

`s3cost` is a Custom Cost plugin for OpenCost that reads billing cost documents from CSV or XLSX files stored in S3-compatible object storage or from a local file.

## Features

- CSV, TSV and XLSX input documents.
- S3-compatible object storage with SigV4 signing and path-style addressing.
- Local file source for XML/CSV fixtures and offline use.
- Configurable column mapping with common billing field aliases.
- Configurable date layouts and timezone.
- Filters by account, cloud, folder and service.
- Daily aggregation by service and resource attributes.
- Missing daily S3 objects are treated as empty days.
- In-memory cache for downloaded objects.

The plugin returns daily Custom Cost responses. Hourly request windows are returned as empty responses with `granularity=daily`.

## Build

The plugin is built as part of the OpenCost image build:

```bash
just build-binary
```

Binaries:

```text
plugins/s3cost/s3cost.ocplugin.linux.amd64
plugins/s3cost/s3cost.ocplugin.linux.arm64
```

In the container image the binary is installed at:

```text
/opt/opencost/plugin-custom/bin/s3cost.ocplugin.linux.<arch>
```

## Configuration

OpenCost discovers plugins by reading `<plugin-name>_config.json` from `PLUGIN_CONFIG_DIR` and executing `<plugin-name>.ocplugin.<os>.<arch>` from `PLUGIN_EXECUTABLE_DIR`.

Example `s3cost_config.json`:

```json
{
  "cost_source": "cloud-billing",
  "account_name": "default",
  "currency": "USD",
  "timezone": "UTC",
  "request_timeout": "5m",
  "date_layouts": ["2006-01-02", "20060102"],
  "source": {
    "type": "s3",
    "format": "auto",
    "s3": {
      "bucket": "billing-reports",
      "prefix": "reports/",
      "object_pattern": "reports/{date}.csv",
      "endpoint": "https://s3.example.com",
      "region": "us-east-1",
      "path_style": true,
      "date_layout": "20060102",
      "delimiter": ","
    }
  },
  "fields": {
    "date": "date",
    "service_id": "service_id",
    "service_name": "service_name",
    "list_cost": "cost",
    "billed_cost": "",
    "credit": "credit",
    "currency": "currency",
    "account_id": "account_id",
    "cloud_id": "cloud_id",
    "folder_id": "folder_id",
    "resource_id": "resource_id",
    "sku_id": "sku_id",
    "sku_name": "sku_name"
  },
  "filters": {
    "account_ids": [],
    "cloud_ids": [],
    "folder_ids": [],
    "service_ids": []
  }
}
```

### Source types

`source.type = "s3"`:

- `bucket` is required.
- `object_pattern` supports `{date}`. When it contains `{date}`, the plugin downloads one object per day in the requested window and ignores missing objects (404).
- Without `{date}`, one object is downloaded for the whole request window.
- `format`: `auto`, `csv` or `xlsx`. `auto` uses the file extension.
- `path_style`: `true` uses `https://endpoint/bucket/key`; `false` uses virtual-hosted `https://bucket.endpoint/key`.
- `endpoint`, `region`, `access_key`, `secret_key`, `session_token` can also be supplied through environment variables:
  - `S3_ENDPOINT` or `AWS_ENDPOINT_URL`
  - `S3_REGION`, `AWS_DEFAULT_REGION` or `AWS_REGION`
  - `S3_BUCKET`, `S3_PREFIX`
  - `S3_ACCESS_KEY` or `AWS_ACCESS_KEY_ID`
  - `S3_SECRET_KEY` or `AWS_SECRET_ACCESS_KEY`
  - `S3_SESSION_TOKEN` or `AWS_SESSION_TOKEN`

`source.type = "file"`:

```json
{
  "source": {
    "type": "file",
    "format": "auto",
    "file": {
      "path": "/var/lib/billing/report.xlsx",
      "delimiter": ","
    }
  }
}
```

### Field mapping

If a field mapping is empty, the plugin looks up default aliases:

- date: `date`, `billing_date`, `usage_date`, `start_date`, `timestamp`
- service id: `service_id`, `service`, `service_code`, `product_code`
- service name: `service_name`, `service`, `product`, `product_name`
- list cost: `list_cost`, `cost`, `amount`, `gross_cost`, `unblended_cost`
- billed cost: `billed_cost`, `billed`, `net_cost`, `total_cost`
- credit: `credit`, `credits`, `discount`, `discounts`
- currency: `currency`, `currency_code`
- account: `account_id`, `billing_account_id`, `payer_account_id`
- cloud: `cloud_id`, `provider_account_id`
- folder: `folder_id`, `project_id`, `tenant_id`
- resource: `resource_id`, `resource`
- sku: `sku_id`, `sku`

If `billed_cost` is configured and present in a row, it is used directly. Otherwise `billed_cost = list_cost + credit`.

Date values may be parsed with configured layouts or Excel serial dates.
