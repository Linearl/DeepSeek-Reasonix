package main

import (
	"fmt"
	"strings"
)

const (
	maxFileLines     = 800
	maxTestFileLines = 1500
)

// Translation tables are data, not code: they grow one entry per UI string, so
// a ceiling there fires on every new label without ever pointing at something
// worth splitting.
var sizeExemptPrefixes = []string{
	"desktop/frontend/src/locales/",
}

func sizeExempt(rel string) bool {
	for _, prefix := range sizeExemptPrefixes {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	return false
}

func checkSize(s *sourceFile) []Finding {
	rule, limit := ruleFileSize, maxFileLines
	if s.isTest() {
		rule, limit = ruleTestSize, maxTestFileLines
	}
	if s.lines <= limit || sizeExempt(s.rel) {
		return nil
	}
	return []Finding{{File: s.rel, Line: 1, Rule: rule,
		Msg: fmt.Sprintf("%d lines exceeds the %d-line ceiling", s.lines, limit), Weight: s.lines - limit}}
}
