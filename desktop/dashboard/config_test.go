package dashboard

import (
	"strings"
	"testing"
)

func TestHostedKubectlContextIsPublicRuntimeConfiguration(t *testing.T) {
	t.Setenv("KUBECTL_CONTEXT", "admin@cluster.example.com")
	cfg := LoadConfig(nil)
	if cfg.KubeContext != "admin@cluster.example.com" {
		t.Fatalf("context %q", cfg.KubeContext)
	}
	d := New(cfg)
	if d.GetConfig().KubeContext != cfg.KubeContext {
		t.Fatal("command context missing from dashboard configuration")
	}
}

func TestDesktopProcessFlags(t *testing.T) {
	for _, arg := range []string{"--status", "--pid", "--stop", "--restart"} {
		cfg := LoadConfig([]string{arg})
		if cfg.FlagError != nil || !(cfg.Status || cfg.PID || cfg.Stop || cfg.Restart) {
			t.Fatalf("%s: %v", arg, cfg.FlagError)
		}
	}
	if cfg := LoadConfig([]string{"--unknown-option"}); cfg.FlagError == nil {
		t.Fatal("unknown option ignored")
	}
}

func TestPlatformManagerIsPublicRuntimeConfiguration(t *testing.T) {
	t.Setenv("PLATFORM_MANAGER_URL", "https://platform-manager.example.com/")
	t.Setenv("PLATFORM_MANAGER_RESOURCE", "")
	got := New(LoadConfig(nil)).GetConfig()
	if got.PlatformManagerURL != "https://platform-manager.example.com" || got.PlatformManagerResource != "https://platform-manager.example.com/api" {
		t.Fatalf("default resource: %q %q", got.PlatformManagerURL, got.PlatformManagerResource)
	}

	t.Setenv("PLATFORM_MANAGER_RESOURCE", "https://platform-manager-api")
	if got := LoadConfig(nil); got.PlatformManagerResource != "https://platform-manager-api" {
		t.Fatalf("explicit resource %q", got.PlatformManagerResource)
	}

	t.Setenv("PLATFORM_MANAGER_URL", "")
	data, err := New(LoadConfig(nil)).GetConfigJSON()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "platformManager") {
		t.Fatalf("unset platform-manager published: %s", data)
	}
}
