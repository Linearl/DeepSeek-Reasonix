package agent

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/capability"
	"reasonix/internal/lsp"
	"reasonix/internal/tool"
	_ "reasonix/internal/tool/builtin"
)

func searchBuiltinHits(t *testing.T, proxy tool.Tool, query string) []capabilitySearchResult {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"action": "search", "query": query})
	if err != nil {
		t.Fatal(err)
	}
	out, err := proxy.Execute(t.Context(), raw)
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		Results []capabilitySearchResult `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil || payload.Results == nil {
		t.Fatalf("invalid search result for %q: %v\n%s", query, err, out)
	}
	return payload.Results
}

func TestBuiltinSearchExactAndTies(t *testing.T) {
	proxy := groupTestFrontend(t, []string{"memory", "wait", "task", "tasklist", "send_message", "sample_z", "sample_a"})
	for _, query := range []string{"memory", "tool:memory", "MEMORY", "wait", "task", "tasklist", "send_message"} {
		hits := searchBuiltinHits(t, proxy, query)
		want := "tool:" + strings.TrimPrefix(strings.ToLower(query), "tool:")
		if len(hits) == 0 || hits[0].CapabilityID != want {
			t.Errorf("%q: want %s first, got %+v", query, want, hits)
		}
	}
	hits := searchBuiltinHits(t, proxy, "memory")
	if len(hits) < 2 || hits[1].CapabilityID != "tool:group/memory" {
		t.Errorf("memory group missing behind tool: %+v", hits)
	}
	hits = searchBuiltinHits(t, proxy, "sample")
	if len(hits) != 2 || hits[0].Name != "sample_a" || hits[1].Name != "sample_z" {
		t.Errorf("tied hits: %+v", hits)
	}
}

type searchSchemaCounter struct {
	stubTool
	calls int
}

func (s *searchSchemaCounter) Schema() json.RawMessage {
	s.calls++
	return s.stubTool.Schema()
}

func TestBuiltinSearchExactSkipsUnrelatedSchema(t *testing.T) {
	proxy := groupTestFrontend(t, []string{"read_file", "write_file"})
	unrelated := &searchSchemaCounter{stubTool: stubTool{"write_file"}}
	proxy.registry.Add(unrelated)
	unrelated.calls = 0 // Add canonicalizes the schema once, before search.
	for _, query := range []string{"read_file", "tool:read_file"} {
		hits := searchBuiltinHits(t, proxy, query)
		if len(hits) != 1 || hits[0].Name != "read_file" || unrelated.calls != 0 {
			t.Fatalf("%q: unrelated schema read %d times, hits %+v", query, unrelated.calls, hits)
		}
	}
}

func TestBuiltinSearchPurposes(t *testing.T) {
	proxy := groupTestFrontend(t, []string{
		"grep", "glob", "ls", "memory", "read_file", "multi_edit", "web_fetch", "history", "list_sessions",
		"tasklist", "todo_read", "todo_write", "task", "heartbeat_task_list", "parallel_tasks", "bash_output", "wait",
		"mailbox", "send_message", "session_hub", "create_worktree",
	})
	proxy.registry.Add(NewSessionHubTool(SessionHubTargets{
		Send: stubTool{"talk_to_session"}, Contacts: stubTool{"list_addressable_sessions"}, Status: stubTool{"get_session_status"},
	}))
	for _, tc := range []struct{ query, name, action string }{
		{"在文件内容里搜索正则", "grep", ""},
		{"按文件名查找", "glob", ""},
		{"列出当前目录", "ls", ""},
		{"同一个文件改多个位置", "multi_edit", ""},
		{"搜索历史对话", "history", ""},
		{"查找记忆", "memory", ""},
		{"等待后台任务完成", "wait", ""},
		{"看后台作业的日志", "bash_output", ""},
		{"列出会话", "list_sessions", ""},
		{"给别的会话发消息", "session_hub", "send"},
		{"send a message to another session", "session_hub", "send"},
		{"给子代理发消息", "send_message", ""},
		{"send message to sub-agent", "send_message", ""},
		{"查会话联系人", "session_hub", "contacts"},
		{"帮忙查联系人", "session_hub", "contacts"},
		{"通讯录里有哪些联系人", "session_hub", "contacts"},
		{"联系人现在忙不忙", "session_hub", "status"},
		{"查联系人的信息和在线状态", "session_hub", "status"},
		{"在线的联系人有哪些", "session_hub", "status"},
		{"which contacts are idle", "session_hub", "status"},
		{"对方会话是否在线", "session_hub", "status"},
		{"查询信箱", "mailbox", ""},
		{"查看当前待办", "todo_read", ""},
		{"列出当前会话的任务列表", "todo_read", ""},
		{"更新待办", "todo_write", ""},
		{"查项目任务库", "tasklist", ""},
		{"委派任务", "task", ""},
		{"并行派任务", "parallel_tasks", ""},
		{"列出定时任务", "heartbeat_task_list", ""},
		{"scheduled heartbeat tasks", "heartbeat_task_list", ""},
		{"fetch URL", "web_fetch", ""},
		{"create worktree", "create_worktree", ""},
	} {
		t.Run(tc.query, func(t *testing.T) {
			hits := searchBuiltinHits(t, proxy, tc.query)
			if len(hits) != 1 || hits[0].CapabilityID != "tool:"+tc.name {
				t.Fatalf("want only %s, got %+v", tc.name, hits)
			}
			if tc.action != "" && !strings.Contains(hits[0].CallHint, `"action":"`+tc.action+`"`) {
				t.Errorf("missing action %s: %+v", tc.action, hits)
			}
		})
	}
	for _, query := range []string{
		"不要给其他会话发消息", "查询天气预报", "检查多处拼写", "别发消息给子代理", "查今天的快递是否送达", "查询程序运行速度", "列出日历里的安排",
		"查快递发货信息", "有哪些注意事项", "批量修改日程", "帮我查询课程内容", "给邻居发消息", "查询订单运行态",
	} {
		if hits := searchBuiltinHits(t, proxy, query); len(hits) != 0 {
			t.Errorf("unexpected recommendation for %q: %+v", query, hits)
		}
	}
	for query, want := range map[string][]string{
		"任务":   {"todo_read", "tasklist", "task", "heartbeat_task_list"},
		"发送消息": {"send_message", "session_hub"},
		"搜索文件": {"glob", "grep"},
	} {
		hits := searchBuiltinHits(t, proxy, query)
		var names []string
		for _, hit := range hits {
			if hit.Description == "" || strings.HasPrefix(hit.Description, "stub ") {
				t.Errorf("missing distinction for %s: %+v", query, hit)
			}
			names = append(names, hit.Name)
		}
		if !slices.Equal(names, want) {
			t.Errorf("%s: got %v, want %v", query, names, want)
		}
	}
}

func TestBuiltinSearchFrontedActions(t *testing.T) {
	reg := tool.NewRegistry()
	cfg := SessionCollabConfig{}
	send, delivery := NewTalkToSessionTool(cfg), NewGetMessageStatusTool(cfg)
	budget, ok := tool.LookupBuiltin("extend_research_budget")
	if !ok {
		t.Fatal("missing budget contract")
	}
	reg.Add(send)
	reg.Add(delivery)
	reg.Add(budget)
	hub := SessionHubTargets{Send: send, DeliveryStatus: delivery, Budget: budget,
		Contacts: NewListAddressableSessionsTool(cfg), Status: NewGetSessionStatusTool(cfg),
		Tail: NewReadSessionTailTool(cfg), Purpose: NewSetSessionPurposeTool(cfg),
		Create: NewCreateCollabSessionTool("", nil), Card: NewTaskCardTool(TaskCardConfig{Enabled: true}),
	}
	for _, target := range []tool.Tool{hub.Contacts, hub.Status, hub.Tail, hub.Purpose, hub.Create, hub.Card} {
		reg.Add(target)
	}
	reg.Add(NewSessionHubTool(hub))
	reg.Add(NewChannelTool(cfg))
	reg.Add(NewChannelListAliasTool(cfg))
	reg.Add(NewChannelSendAliasTool(cfg))
	reg.Add(NewChannelInviteAliasTool(cfg))
	reg.Add(NewChannelCancelAliasTool(cfg))
	reg.Add(NewChannelSetDeputyAliasTool(cfg))
	reg.Add(NewChannelCreateAliasTool(cfg))
	reg.Add(NewChannelReadAliasTool(cfg))
	self := stubTool{"set_session_title"}
	reg.Add(NewRenameTool(cfg, nil, self))
	reg.Add(NewSetSessionTitleAliasTool(self))
	reg.Add(NewRenameTopicAliasTool(cfg, nil))
	reg.Add(NewRenameSessionAliasTool(cfg, nil))
	for _, target := range lsp.Tools(nil) {
		reg.Add(target)
	}
	cat := capability.BuildCatalog(capability.CatalogOptions{Tools: reg.AllContractEntries()})
	proxy := NewUseCapabilityTool(t.Context(), nil, nil, reg, nil, nil, func() capability.Catalog { return cat })
	for _, tc := range []struct{ query, entry, action, required string }{
		{"talk_to_session", "session_hub", "send", "message to"},
		{"tool:get_message_status", "session_hub", "delivery_status", "message_id"},
		{"extend_research_budget", "session_hub", "budget", "reason"},
		{"list_addressable_sessions", "session_hub", "contacts", ""},
		{"get_session_status", "session_hub", "status", ""},
		{"read_session_tail", "session_hub", "tail", "target"},
		{"create_collab_session", "session_hub", "create", "title purpose group"},
		{"set_session_purpose", "session_hub", "purpose", "purpose"},
		{"task_card", "session_hub", "card", "card_action"},
		{"channel_list", "channel", "list", ""},
		{"channel_send", "channel", "send", "channel message"},
		{"channel_invite", "channel", "invite", "channel contacts"},
		{"channel_read", "channel", "read", "channel"},
		{"channel_cancel", "channel", "cancel", "channel messageId"},
		{"channel_set_deputy", "channel", "set_deputy", "channel contact"},
		{"channel_create", "channel", "create", "name"},
		{"rename_session", "rename", "session", "target title"},
		{"rename_topic", "rename", "topic", "title topic_id"},
		{"set_session_title", "rename", "self", "title"},
		{"lsp_definition", "lsp", "definition", "file line symbol"},
		{"lsp_references", "lsp", "references", "file line symbol"},
		{"lsp_diagnostics", "lsp", "diagnostics", "file"},
		{"lsp_hover", "lsp", "hover", "file line symbol"},
	} {
		hits := searchBuiltinHits(t, proxy, tc.query)
		if len(hits) != 1 || hits[0].CapabilityID != "tool:"+tc.entry {
			t.Fatalf("%s: got %+v", tc.query, hits)
		}
		var hint struct {
			Action    string         `json:"action"`
			ID        string         `json:"capability_id"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal([]byte(hits[0].CallHint), &hint); err != nil || hint.Action != "call" || hint.ID != hits[0].CapabilityID || hint.Arguments["action"] != tc.action {
			t.Errorf("%s: invalid call hint %s (%v)", tc.query, hits[0].CallHint, err)
		}
		for _, key := range strings.Fields(tc.required) {
			if !slices.Contains(hits[0].RequiredArguments, key) || hint.Arguments[key] == nil || hint.Arguments[key] == "" {
				t.Errorf("missing required %s in %+v", key, hits[0])
			}
		}
		// Resolve the envelope and validate its shape without running any target.
		rc, err := proxy.ResolveCall(t.Context(), json.RawMessage(hits[0].CallHint))
		if err != nil || rc.SkipExecute || rc.TargetName != tc.entry || !targetAcceptsArguments(rc.Target, rc.Args) {
			t.Errorf("%s: unresolved or invalid template %q (%v)", tc.query, hits[0].CallHint, err)
		}
		if tc.action == "budget" && (!strings.Contains(hits[0].Description, "nudge") || hits[0].OfferCondition != offerNoteResearchBudget) {
			t.Errorf("missing budget guard: %+v", hits[0])
		}
	}

	reg.Add(NewSessionHubTool(SessionHubTargets{Send: send}))
	reg.RemovePrefix("talk_to_session")
	for _, query := range []string{"get_message_status", "extend_research_budget", "talk_to_session", "投递状态", "查询联系人"} {
		if hits := searchBuiltinHits(t, proxy, query); len(hits) != 0 {
			t.Errorf("missing target or unavailable action for %q: %+v", query, hits)
		}
	}
	reg.Add(send)
	reg.RemovePrefix("session_hub")
	if hits := searchBuiltinHits(t, proxy, "talk_to_session"); len(hits) != 0 {
		t.Errorf("removed hub returned from stale catalog: %+v", hits)
	}
}

func TestBuiltinSearchSymbolDomain(t *testing.T) {
	proxy := groupTestFrontend(t, []string{"lsp"})
	proxy.registry.Add(lsp.NewLspTool(nil))
	for _, tc := range []struct {
		action  string
		queries []string
	}{
		{"definition", []string{"这个函数在哪实现", "跳到变量的声明", "go to definition"}},
		{"references", []string{"查找所有引用", "哪些地方用过这个变量", "find all references"}},
		{"", []string{"查字典里的词语定义", "帮我找论文引用", "查找书籍的引用位置"}},
	} {
		for _, query := range tc.queries {
			hits := searchBuiltinHits(t, proxy, query)
			if tc.action == "" {
				if len(hits) != 0 {
					t.Errorf("wrong domain for %q: %+v", query, hits)
				}
				continue
			}
			if len(hits) != 1 || !strings.Contains(hits[0].CallHint, `"action":"`+tc.action+`"`) {
				t.Errorf("wrong symbol action for %q: %+v", query, hits)
			}
		}
	}
}

func TestBuiltinSearchReorderedConcepts(t *testing.T) {
	proxy := groupTestFrontend(t, []string{
		"grep", "glob", "read_file", "ls", "web_fetch", "multi_edit", "create_worktree",
		"tasklist", "todo_read", "parallel_tasks", "heartbeat_task_list", "bash_output", "wait",
		"list_sessions", "history", "memory", "send_message", "session_hub",
	})
	proxy.registry.Add(NewSessionHubTool(SessionHubTargets{Send: stubTool{"talk_to_session"}}))
	for _, tc := range []struct {
		want    string
		queries []string
	}{
		{"grep", []string{"在项目代码里检索关键词", "字符串在哪些文件中出现", "locate text across files"}},
		{"glob", []string{"查找后缀为 .go 的文件", "按名称筛选目录里的文件", "list files named main.go"}},
		{"ls", []string{"这个目录里有什么", "文件夹下的文件都列出来", "show what is in the folder"}},
		{"read_file", []string{"把文件前十行读出来", "查看文件内容", "read the source file"}},
		{"multi_edit", []string{"几段文字在同一文件中一起替换", "在一个文件中同时改两处", "make several changes in one file"}},
		{"create_worktree", []string{"工作树能否帮我新建一个", "另开独立的 Git 工作树", "add a new git work tree"}},
		{"web_fetch", []string{"请把链接指向的内容取回来", "读一下这个网页", "retrieve a web page"}},
		{"tasklist", []string{"按编号查询项目里的任务", "项目中所有工作项", "show tasks for a project"}},
		{"todo_read", []string{"本轮还有哪些任务", "当前会话里没做完的事项", "show my todo items"}},
		{"heartbeat_task_list", []string{"周期执行的作业有哪些", "任务里哪些是定时跑的", "list recurring jobs"}},
		{"parallel_tasks", []string{"把几项子任务同时分派出去", "并发启动子代理", "dispatch several tasks"}},
		{"bash_output", []string{"拉取异步作业的标准输出", "日志从后台任务里读取", "show background process logs"}},
		{"wait", []string{"等这个后台命令跑完", "后台作业要等待结束", "await the background process"}},
		{"list_sessions", []string{"会话都列出来", "显示已保存的对话", "show saved conversations"}},
		{"history", []string{"在以前的对话里搜关键词", "检索聊天记录", "find text in past conversations"}},
		{"memory", []string{"从长期记忆里找信息", "检索之前记住的内容", "look up saved memories"}},
		{"send_message", []string{"消息发给子智能体", "给子代理捎个信件", "notify the child agent"}},
		{"session_hub", []string{"把消息发给另一会话", "给别的对话捎句话", "notify another session"}},
	} {
		for _, query := range tc.queries {
			hits := searchBuiltinHits(t, proxy, query)
			if len(hits) == 0 || hits[0].Name != tc.want {
				t.Errorf("%q: want %s first, got %+v", query, tc.want, hits)
			}
		}
	}
}

func TestBuiltinSearchScope(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Add(stubTool{"tasklist"})
	reg.Add(stubTool{"grep"})
	reg.Add(stubTool{"talk_to_session"})
	reg.Add(NewSessionHubTool(SessionHubTargets{Send: stubTool{"talk_to_session"}}))
	var cat capability.Catalog
	proxy := NewUseCapabilityTool(t.Context(), nil, nil, reg, nil, nil, func() capability.Catalog { return cat })
	for _, entries := range [][]capability.Entry{nil, {}, {
		{ID: "tool:tasklist", Kind: capability.KindTool, Name: "tasklist", Status: capability.StatusDisabled},
		{ID: "tool:grep", Kind: capability.KindTool, Name: "grep", Status: capability.StatusFailed},
	}} {
		cat.Entries = entries
		for _, query := range []string{"任务库", "tasklist", "搜索文件内容", "talk_to_session", "给别的会话发消息", "!!!"} {
			if hits := searchBuiltinHits(t, proxy, query); len(hits) != 0 {
				t.Errorf("out-of-scope results for %s: %+v", query, hits)
			}
		}
	}
	reg.Add(proxy)
	cat = capability.BuildCatalog(capability.CatalogOptions{Tools: reg.AllContractEntries()})
	restricted := ReadOnlySubagentToolRegistryForDepth(reg, []string{"mcp-server:teamsrv"}, 1, 1)
	out := runRoleToolProbe(t, restricted, Options{ReadOnlyExecution: true}, `{"action":"search","query":"talk_to_session"}`)
	var payload struct {
		Results []capabilitySearchResult `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil || payload.Results == nil || len(payload.Results) != 0 || strings.Contains(out, "session_hub") {
		t.Fatalf("restricted search should be an empty success, got %s", out)
	}
}
