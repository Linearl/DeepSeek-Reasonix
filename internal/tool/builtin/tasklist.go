package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"reasonix/internal/tasklist"
)

// TasklistTool is the exported alias boot registers behind the lab switch.
type TasklistTool = tasklistTool

// tasklistTool is the agent-facing READ half of tl1746 phase 1 (双通道定稿
// 20261125：rx=工具列表或技能脚本，外部 agent=技能脚本；工具层是体验改善的
// 快捷方式，长期形态候观察). Read-only red line: this tool never writes the
// db — all mutations stay in tl.py / the ll-tasklist-management skill script
// (db=authority, changelog/backup ride along).
//
// Gate: registered by boot only when experimental_tasklist_tools is on
// (未稳定档，默认关) — deliberately NO init() registration, so an off switch
// keeps the tool out of Builtins() entirely (schema never visible to the
// model; same shape as ExperimentalUIDriver).
type tasklistTool struct{}

func (tasklistTool) Name() string { return "tasklist" }

func (tasklistTool) Description() string {
	return "Query the tasklist database (read-only): show one task by number, list tasks filtered by status/priority/domain, or search titles/bodies. Mutations (add/set/edit/commit) are NOT part of this tool — use the ll-tasklist-management skill script (tl.py) for writes. Schema: {action:\"show\", num} | {action:\"list\", status?, prio?, domain?, limit?} | {action:\"search\", query, limit?}. db defaults to the built-in global location; pass db to point at another tasklist file (project-level db, must end in .db)."
}

func (tasklistTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
  "action":{"type":"string","enum":["show","list","search"],"description":"show = one task by num; list = filtered listing; search = keyword match over title+body."},
  "num":{"type":"integer","description":"Task number (action=show)."},
  "status":{"type":"string","description":"Filter by status (action=list): pending|in_progress|partial|watching|blocked|done|verified|cancelled."},
  "prio":{"type":"string","description":"Filter by priority (action=list): P0|P1|P2|P3."},
  "domain":{"type":"string","description":"Substring filter on domain (action=list)."},
  "query":{"type":"string","description":"Keyword (action=search), case-insensitive substring over title and body."},
  "limit":{"type":"integer","description":"Max rows (list/search), default 20, cap 100."},
  "db":{"type":"string","description":"Optional db file path override (project-level tasklist; must end in .db)."}
},"required":["action"]}`)
}

func (tasklistTool) ReadOnly() bool { return true }

func (tasklistTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Action string `json:"action"`
		Num    int    `json:"num"`
		Status string `json:"status"`
		Prio   string `json:"prio"`
		Domain string `json:"domain"`
		Query  string `json:"query"`
		Limit  int    `json:"limit"`
		DB     string `json:"db"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &p); err != nil {
			return "", fmt.Errorf("invalid args: %w", err)
		}
	}
	path := tasklist.Resolve(p.DB)
	if path == "" {
		return "", fmt.Errorf("tasklist db path unavailable (set APPDATA or pass db)")
	}
	db, err := tasklist.Open(path)
	if err != nil {
		return "", err
	}
	defer db.Close()

	limit := p.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}

	switch p.Action {
	case "show":
		row := db.QueryRowContext(ctx,
			"SELECT num,title,status,prio_mark,domain,created_at,done_at,commit_ref,block_reason,leftover FROM tasks WHERE num=?", p.Num)
		var num int
		var title, status, prio, domain, created string
		var doneAt, commitRef, blockReason, leftover nullStr
		if err := row.Scan(&num, &title, &status, &prio, &domain, &created, &doneAt, &commitRef, &blockReason, &leftover); err != nil {
			if strings.Contains(err.Error(), "no rows") {
				return fmt.Sprintf("task %d not found", p.Num), nil
			}
			return "", err
		}
		var b strings.Builder
		fmt.Fprintf(&b, "#%d %s\nstatus=%s prio=%s domain=%s created=%s", num, title, status, prio, domain, created)
		if doneAt.Valid && doneAt.s != "" {
			fmt.Fprintf(&b, " done_at=%s", doneAt.s)
		}
		if blockReason.Valid && blockReason.s != "" {
			fmt.Fprintf(&b, "\nblock_reason=%s", blockReason.s)
		}
		if leftover.Valid && leftover.s != "" {
			fmt.Fprintf(&b, "\nleftover=%s", leftover.s)
		}
		if commitRef.Valid && commitRef.s != "" {
			fmt.Fprintf(&b, "\nnote=%s", commitRef.s)
		}
		return b.String(), nil

	case "list", "search":
		q := "SELECT num,title,status,prio_mark,domain FROM tasks WHERE 1=1"
		var args2 []any
		if p.Status != "" {
			q += " AND status=?"
			args2 = append(args2, p.Status)
		}
		if p.Prio != "" {
			q += " AND prio_mark=?"
			args2 = append(args2, strings.ToUpper(p.Prio))
		}
		if p.Domain != "" {
			q += " AND domain LIKE ?"
			args2 = append(args2, "%"+p.Domain+"%")
		}
		if p.Action == "search" {
			if strings.TrimSpace(p.Query) == "" {
				return "", fmt.Errorf("search requires query")
			}
			like := "%" + strings.ToLower(p.Query) + "%"
			q += " AND (LOWER(title) LIKE ? OR LOWER(COALESCE(body,'')) LIKE ?)"
			args2 = append(args2, like, like)
		}
		q += " ORDER BY num DESC LIMIT ?"
		args2 = append(args2, limit)
		rows, err := db.QueryContext(ctx, q, args2...)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		var b strings.Builder
		n := 0
		for rows.Next() {
			var num int
			var title, status, prio, domain string
			if err := rows.Scan(&num, &title, &status, &prio, &domain); err != nil {
				return "", err
			}
			n++
			fmt.Fprintf(&b, "#%d [%s] %s %s | %s\n", num, status, prio, domain, title)
		}
		if n == 0 {
			return "0 matches", nil
		}
		return fmt.Sprintf("%d matches (limit %d):\n%s", n, limit, b.String()), nil

	default:
		return "", fmt.Errorf("unknown action %q (show|list|search)", p.Action)
	}
}

// nullStr scans nullable TEXT columns without pulling database/sql into every
// call site's declarations.
type nullStr struct {
	s     string
	Valid bool
}

func (n *nullStr) Scan(src any) error {
	if src == nil {
		n.Valid = false
		n.s = ""
		return nil
	}
	n.Valid = true
	switch v := src.(type) {
	case string:
		n.s = v
	case []byte:
		n.s = string(v)
	default:
		n.s = fmt.Sprint(v)
	}
	return nil
}
