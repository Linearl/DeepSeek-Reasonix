package main

import "errors"

var (
	errNoActiveTab          = errors.New("no active tab")
	errMCPPromptUnsupported = errors.New("this runtime cannot answer MCP prompts")
)


