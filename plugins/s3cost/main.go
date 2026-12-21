package main

import (
	"log"
	"os"
	_ "time/tzdata"

	hplugin "github.com/hashicorp/go-plugin"
	ocplugin "github.com/opencost/opencost/core/pkg/plugin"
)

func main() {
	logger := log.New(os.Stderr, "s3cost: ", log.LstdFlags)
	if len(os.Args) != 2 {
		logger.Fatal("usage: s3cost.ocplugin <path-to-s3cost_config.json>")
	}
	cfg, domain, err := loadConfig(os.Args[1])
	if err != nil {
		logger.Fatalf("load config: %v", err)
	}
	impl, err := newS3CostPlugin(cfg, domain)
	if err != nil {
		logger.Fatalf("initialize plugin: %v", err)
	}
	hplugin.Serve(&hplugin.ServeConfig{
		HandshakeConfig: hplugin.HandshakeConfig{
			ProtocolVersion:  1,
			MagicCookieKey:   "PLUGIN_NAME",
			MagicCookieValue: domain,
		},
		Plugins: map[string]hplugin.Plugin{
			"CustomCostSource": &ocplugin.CustomCostPlugin{Impl: impl},
		},
		GRPCServer: hplugin.DefaultGRPCServer,
	})
}
