package main


// MCPCapabilityView is one row of the four-layer MCP capability matrix shown
// in the MCP panel: what this desktop declares and what live sessions
// negotiated.
type MCPCapabilityView struct {
	ID         string `json:"id"`
	Layer      string `json:"layer"`
	State      string `json:"state"`
	Negotiated bool   `json:"negotiated"`
	Detail     string `json:"detail"`
}

type MCPCapabilityMatrixView struct {
	Views       []MCPCapabilityView `json:"views"`
	HostProfile string              `json:"hostProfile"`
}


