package main

import (
	"fmt"
	"net/url"
	"strings"

)

// MCPAppInstanceView describes one live App surface for the frontend.
type MCPAppInstanceView struct {
	InstanceToken  string `json:"instanceToken"`
	TabID          string `json:"tabId"`
	Server         string `json:"server"`
	Tool           string `json:"tool"`
	OuterURL       string `json:"outerUrl"`
	ResourceQuery  string `json:"resourceQuery"`
	ResourceDigest string `json:"resourceDigest"`
}















func validatedAppLink(rawURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, fmt.Errorf("MCP App links must use a credential-free http(s) URL")
	}
	return u, nil
}








