package config

import "testing"

func TestParsePlatformName(t *testing.T) {
	for _, good := range []string{"airstrip", "ab", "a1", "deploy2go", "abcdefghijklmnop"} {
		if _, err := ParsePlatformName(good); err != nil {
			t.Errorf("%q rejected: %v", good, err)
		}
	}
	for _, bad := range []string{"", "a", "Airstrip", "air-strip", "air_strip", "1air", "air.strip", "abcdefghijklmnopq", "air strip"} {
		if _, err := ParsePlatformName(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestPlatformNameFromEnv(t *testing.T) {
	t.Setenv("PLATFORM_NAME", "")
	if got := PlatformNameFromEnv(); got != DefaultPlatformName {
		t.Fatalf("default: got %q", got)
	}
	t.Setenv("PLATFORM_NAME", "hangar")
	if got := PlatformNameFromEnv(); got != "hangar" {
		t.Fatalf("env: got %q", got)
	}
	t.Setenv("PLATFORM_NAME", "Not-Valid")
	defer func() {
		if recover() == nil {
			t.Fatal("bad PLATFORM_NAME did not fail fast")
		}
	}()
	PlatformNameFromEnv()
}

func TestProductNameFromEnv(t *testing.T) {
	t.Setenv("PRODUCT_NAME", "")
	if got := ProductNameFromEnv(); got != DefaultProductName {
		t.Fatalf("default: got %q", got)
	}
	t.Setenv("PRODUCT_NAME", "Hangar")
	if got := ProductNameFromEnv(); got != "Hangar" {
		t.Fatalf("env: got %q", got)
	}
}

func TestStackName(t *testing.T) {
	c := CoreConfig{AppName: "hangar", Stage: "prod"}
	if got := c.StackName("network"); got != "hangar-prod-network" {
		t.Fatalf("got %q", got)
	}
}
