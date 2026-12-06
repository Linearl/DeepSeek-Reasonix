package main

import (
)

// PromptAnswerView is the Wails-safe union for all interactive cards.
type PromptAnswerView struct {
	Questions []QuestionAnswer `json:"questions,omitempty"`
	Allow     bool             `json:"allow,omitempty"`
	Session   bool             `json:"session,omitempty"`
	Persist   bool             `json:"persist,omitempty"`
	Action    string           `json:"action,omitempty"`
	Feedback  string           `json:"feedback,omitempty"`
	Content   map[string]any   `json:"content,omitempty"`
}

type PromptIdentityView struct {
	PromptID     string `json:"promptId"`
	TurnID       string `json:"turnId"`
	RuntimeEpoch string `json:"runtimeEpoch,omitempty"`
	Kind         string `json:"kind"`
}
















