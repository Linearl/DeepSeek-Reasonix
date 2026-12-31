package main

import (
	"fmt"
	"reflect"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/provider"
)

func TestHistorySliceSwitchAndReopenSameTitle(t *testing.T) {
	isolateDesktopUserDirs(t)
	const turns = 125
	tabs := []*WorkspaceTab{
		{ID: "A", Scope: "global"},
		{ID: "B", Scope: "global"},
		{ID: "P", Scope: "project", WorkspaceRoot: t.TempDir()},
	}
	baseline := map[string][]HistoryMessage{}
	for _, tab := range tabs {
		var msgs []provider.Message
		for i := 1; i <= turns; i++ {
			user := historySliceUser(i, fmt.Sprintf("%s-%03d", tab.ID, i))
			if i == 1 {
				user.Images = []string{"data:image/png;base64,iVBORw0KGgo="}
			}
			msgs = append(msgs, user)
			if i == 63 {
				msgs = append(msgs, historySliceUser(i, agent.MidTurnSteerPrefix+"\n"+tab.ID+"-guide"))
				tool := historySliceToolTurn(i)
				msgs = append(msgs, tool[1:len(tool)-1]...)
			}
			msgs = append(msgs, historySliceAssistant(i, fmt.Sprintf("%s-reply-%03d", tab.ID, i)))
		}
		dir := tabSessionDir(tab)
		name := "same.jsonl"
		if tab.ID == "B" {
			name = "other.jsonl"
		}
		_, tab.SessionPath = saveHistorySliceSession(t, dir, name, msgs)
		baseline[tab.ID] = referenceHistoryRows(t, dir, tab.SessionPath)
	}

	var app *App
	for round := 1; round <= 3; round++ {
		if round == 1 || round == 3 {
			app = NewApp()
			for _, tab := range tabs {
				app.tabs[tab.ID] = &WorkspaceTab{
					ID: tab.ID, Scope: tab.Scope, TopicTitle: "same",
					WorkspaceRoot: tab.WorkspaceRoot, SessionPath: tab.SessionPath,
					BuildCancel: func() {}, // Hold at the pre-controller cold read boundary.
				}
				app.tabOrder = append(app.tabOrder, tab.ID)
			}
		}
		for _, tab := range tabs {
			if err := app.SetActiveTab(tab.ID); err != nil {
				t.Fatal(err)
			}
			if app.activeTabID != tab.ID || tabCurrentSessionPath(app.tabs[tab.ID]) != tab.SessionPath {
				t.Fatalf("wrong binding for %s", tab.ID)
			}
			pages := collectHistorySlicePages(t, app, tab.ID, HistorySliceRequest{Turns: 60})
			rows := referenceHistoryRows(t, tabSessionDir(tab), tab.SessionPath)
			if !reflect.DeepEqual(rows, baseline[tab.ID]) || len(pages) < 3 || !pages[0].RevisionKnown {
				t.Fatalf("%s round %d: unexpected replay or window: rows=%d pages=%d revision=%d", tab.ID, round, len(rows), len(pages), pages[0].Revision)
			}
			assertPagesMatchReference(t, pages, rows)
			if len(rows) < turns*2 || rows[0].Content != tab.ID+"-001" || rows[124].Content != tab.ID+"-063" {
				t.Fatalf("unexpected marker sequence for %s", tab.ID)
			}
			t.Logf("round=%d tab=%s revision=%d pages=%d rows=%d first=%q middle=%q last=%q", round, tab.ID, pages[0].Revision, len(pages), len(rows), rows[0].Content, rows[124].Content, rows[len(rows)-1].Content)
		}
		if round == 1 {
			tab := tabs[0]
			writer, err := agent.LoadSession(tab.SessionPath)
			if err != nil {
				t.Fatal(err)
			}
			writer.Add(historySliceUser(126, "A-126"))
			if err := writer.Save(tab.SessionPath); err != nil {
				t.Fatal(err)
			}
			rows := referenceHistoryRows(t, tabSessionDir(tab), tab.SessionPath)
			if len(rows) != len(baseline["A"])+1 || !reflect.DeepEqual(rows[:len(rows)-1], baseline["A"]) || rows[len(rows)-1].Content != "A-126" {
				t.Fatal("append replaced the baseline")
			}
			baseline["A"] = rows
		}
	}
}
