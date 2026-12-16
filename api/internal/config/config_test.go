package config

import "testing"

func TestDerivedNames(t *testing.T) {
	c := Config{PlatformName: "airstrip"}
	if got := c.EnvPrefix(); got != "AIRSTRIP" {
		t.Fatalf("EnvPrefix: %q", got)
	}
	if got := c.RepoConfigFile(); got != "airstrip.json" {
		t.Fatalf("RepoConfigFile: %q", got)
	}
	if got := EnvPrefixFor("hangar2"); got != "HANGAR2" {
		t.Fatalf("EnvPrefixFor: %q", got)
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Setenv("STAGE", "local")
	t.Setenv("PLATFORM_NAME", "")
	t.Setenv("PRODUCT_NAME", "")
	t.Setenv("DEX_CLIENT_ID", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PlatformName != DefaultPlatformName || cfg.ProductName != DefaultProductName {
		t.Fatalf("defaults: %q %q", cfg.PlatformName, cfg.ProductName)
	}
	if cfg.DexClientID != DefaultPlatformName+"-apps" || cfg.SSMAppsRoot != "/"+DefaultPlatformName+"/local/apps" || cfg.DBName != DefaultPlatformName {
		t.Fatalf("derived: dex=%q ssm=%q db=%q", cfg.DexClientID, cfg.SSMAppsRoot, cfg.DBName)
	}
	t.Setenv("PLATFORM_NAME", "hangar")
	t.Setenv("PRODUCT_NAME", "Hangar")
	cfg, _ = Load()
	if cfg.EnvPrefix() != "HANGAR" || cfg.RepoConfigFile() != "hangar.json" || cfg.ProductName != "Hangar" || cfg.DexClientID != "hangar-apps" {
		t.Fatalf("env: %+v", cfg)
	}
}
