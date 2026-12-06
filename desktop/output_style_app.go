package main

import (

)

// OutputStyleOption is one selectable answer style for the lab's 回答风格
// selector (task 385a): a built-in or a custom .md file that actually loaded.
type OutputStyleOption struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Builtin     bool   `json:"builtin"`
	KeepCoding  bool   `json:"keepCoding"`
	Path        string `json:"path"`   // "" for built-ins
	Active      bool   `json:"active"` // matches the persisted [agent] output_style
}

// OutputStyleIssue is a style file that did not load. The boot path skips
// such files silently on purpose; the selector surfaces them, because a file
// the user just wrote that never appears must say why (task 385a: bad
// frontmatter is a visible error, never a silent no-op).
type OutputStyleIssue struct {
	Path   string `json:"path"`
	Name   string `json:"name"`   // filename stem
	Reason string `json:"reason"` // human-readable cause
}

// OutputStyleListView is the whole selector payload in one round trip.
type OutputStyleListView struct {
	// Active is the persisted [agent] output_style ("" = default, no style).
	Active string `json:"active"`
	// Options are the loadable styles, sorted by name (built-ins included).
	Options []OutputStyleOption `json:"options"`
	// Issues are the files List had to skip, sorted by path.
	Issues []OutputStyleIssue `json:"issues"`
	// Dirs is the search path the list was built from, for the "open style
	// directory" hint (the file-management entry itself is task 385c).
	Dirs []string `json:"dirs"`
}








