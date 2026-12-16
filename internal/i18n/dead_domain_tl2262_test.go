package i18n

import (
	"reflect"
	"strings"
	"testing"
)

// dead_domain_tl2262_test.go is the tl2262 break-red copy guard: the upstream
// crash.reasonix.io domain is NXDOMAIN (the release gateway shut down), so no
// user-facing string in ANY language may name it any more — the consent
// notice, the report send prompt, everything describes "the configured
// endpoint" instead. If a catalogue regrows the domain, users are being
// promised uploads that can only fail; this goes red.
func TestNoCatalogueNamesTheRetiredCrashDomain(t *testing.T) {
	catalogues := map[string]Messages{
		"en":    English,
		"zh":    Chinese,
		"zh-TW": ChineseTraditional,
	}
	for tag, catalogue := range catalogues {
		value := reflect.ValueOf(catalogue)
		typ := value.Type()
		for i := 0; i < typ.NumField(); i++ {
			field, ok := value.Field(i).Interface().(string)
			if !ok {
				continue
			}
			if strings.Contains(field, "crash.reasonix.io") {
				t.Fatalf("%s catalogue field %s names the retired upstream domain: %q", tag, typ.Field(i).Name, field)
			}
		}
	}
}

// TestReportEndpointUnconfiguredPresent pins that the tl2262 explanation key
// exists in every catalogue — an empty string would print a blank line
// instead of telling the user why sending is disabled.
func TestReportEndpointUnconfiguredPresent(t *testing.T) {
	for tag, catalogue := range map[string]Messages{
		"en":    English,
		"zh":    Chinese,
		"zh-TW": ChineseTraditional,
	} {
		if strings.TrimSpace(catalogue.ReportEndpointUnconfigured) == "" {
			t.Fatalf("%s catalogue leaves ReportEndpointUnconfigured empty", tag)
		}
	}
}
