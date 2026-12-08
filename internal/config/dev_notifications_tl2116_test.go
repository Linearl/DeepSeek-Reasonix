package config

import (
	"strings"
	"testing"
)

func TestDesktopDevNotifications_DefaultOff(t *testing.T) {
	var nilCfg *Config
	if nilCfg.DesktopDevNotifications() {
		t.Fatal("nil config must default DesktopDevNotifications to false (fail-closed)")
	}
	cfg := Default()
	if cfg.DesktopDevNotifications() {
		t.Fatal("default config must ship experimental_dev_notifications = false (铁律 2)")
	}
}

func TestDesktopDevNotifications_RoundTripRender(t *testing.T) {
	cfg := Default()
	if err := cfg.SetDesktopDevNotifications(true); err != nil {
		t.Fatalf("SetDesktopDevNotifications(true): %v", err)
	}
	if !cfg.DesktopDevNotifications() {
		t.Fatal("expected DesktopDevNotifications() == true after setter")
	}
	rendered := RenderTOMLForScope(cfg, RenderScopeUser)
	if !strings.Contains(rendered, "experimental_dev_notifications = true") {
		t.Fatalf("rendered config missing experimental_dev_notifications = true:\n%s", rendered)
	}
	if err := cfg.SetDesktopDevNotifications(false); err != nil {
		t.Fatalf("SetDesktopDevNotifications(false): %v", err)
	}
	renderedOff := RenderTOMLForScope(cfg, RenderScopeUser)
	if !strings.Contains(renderedOff, "experimental_dev_notifications = false") {
		t.Fatalf("rendered config missing experimental_dev_notifications = false:\n%s", renderedOff)
	}
	project := RenderTOMLForScope(cfg, RenderScopeProject)
	if strings.Contains(project, "experimental_dev_notifications") {
		t.Fatalf("project render leaked desktop-only key experimental_dev_notifications:\n%s", project)
	}
}
