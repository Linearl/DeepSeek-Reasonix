package agent

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"reasonix/internal/capability"
	"reasonix/internal/tool"
)

type builtinSearchTarget struct {
	name, action, purpose string
}

func matchBuiltinSearchTarget(entry capability.Entry, query string, targets []builtinSearchTarget) (builtinSearchTarget, int, bool) {
	var none builtinSearchTarget
	if entry.Kind != capability.KindTool && entry.Kind != capability.KindGroup {
		return none, 0, true
	}
	if entry.Status != "" && entry.Status != capability.StatusReady {
		return none, 0, false
	}
	if entry.Kind == capability.KindGroup {
		// A same-name group remains useful behind the exact callable tool.
		return none, 0, targets == nil || strings.EqualFold(query, entry.Name)
	}
	name := registryToolNameForEntry(entry)
	if aggregate, _ := capability.FrontedAction(name); aggregate != "" {
		return none, 0, false
	}
	if strings.EqualFold(query, name) || strings.EqualFold(query, entry.ID) {
		return none, 12000, true
	}
	for i, target := range targets {
		if name != target.name {
			continue
		}
		if aggregate, action := capability.FrontedAction(strings.TrimPrefix(strings.ToLower(query), "tool:")); aggregate == name && action == target.action {
			return target, 12000, true
		}
		return target, 8000 - i, true
	}
	return none, 0, targets == nil
}

var (
	searchTodo      = builtinSearchTarget{"todo_read", "", "读取当前会话的待办事项"}
	searchProject   = builtinSearchTarget{"tasklist", "", "只读查询项目任务库（TL），按编号、状态或关键词查任务"}
	searchDelegate  = builtinSearchTarget{"task", "", "委派一项新任务给子代理"}
	searchScheduled = builtinSearchTarget{"heartbeat_task_list", "", "列出定时执行的心跳任务"}
	searchChild     = builtinSearchTarget{"send_message", "", "给已派生的子代理发消息，目标是 sa_… 引用"}
	searchSession   = builtinSearchTarget{"session_hub", "send", "给另一会话发消息，按联系人、主题或精确标题定位"}
	searchContents  = builtinSearchTarget{"grep", "", "在文件内容中搜索文本或正则表达式"}
	searchPaths     = builtinSearchTarget{"glob", "", "按文件名或路径通配符查找文件"}
	searchHistory   = builtinSearchTarget{"history", "", "检索已保存的历史对话"}
	searchMemory    = builtinSearchTarget{"memory", "", "检索长期记忆"}
	searchOutput    = builtinSearchTarget{"bash_output", "", "读取后台任务的输出和状态"}
	searchWait      = builtinSearchTarget{"wait", "", "等待后台任务结束并收集结果"}
)

// nil keeps lexical search. A recognized intent restricts native hits to
// its candidates, even when none are available in this session.
func (t *UseCapabilityTool) builtinSearchTargets(query, normalized string) []builtinSearchTarget {
	name := strings.TrimPrefix(strings.ToLower(query), "tool:")
	if entry, action := capability.FrontedAction(name); entry != "" {
		if t.searchScope.tools != nil {
			if _, ok := t.searchScope.tools.Get(name); !ok {
				return []builtinSearchTarget{}
			}
		}
		if t.registry != nil {
			if _, ok := t.registry.Get(name); ok {
				return []builtinSearchTarget{{entry, action, ""}}
			}
		}
		return []builtinSearchTarget{}
	}
	// An exact live name needs no token matches against unrelated native
	// schemas. External entries always retain their original lexical scores.
	if t.registry != nil {
		if _, ok := t.registry.Get(name); ok {
			return []builtinSearchTarget{{name: name}}
		}
	}
	if prefix, _, ok := strings.Cut(strings.ToLower(query), ":"); ok {
		switch prefix {
		case "tool", "skill", "mcp-server", "mcp-tool", "source", "group":
			return nil
		}
	}
	if normalized == "" {
		return nil
	}
	q := newSearchPhrase(normalized)
	if q.has("微信", "钉钉", "飞书", "频道", "群聊", "qq", "channel", "slack") {
		return nil
	}
	if q.has("不要", "禁止", "别发", "无需", "不用", "do not", "don t", "without") {
		return []builtinSearchTarget{}
	}
	if q.child && q.has("消息", "通知", "私信", "留言", "message", "messages", "notify") {
		return q.communicationTargets()
	}
	if targets := q.taskTargets(); targets != nil {
		return targets
	}
	if targets := q.communicationTargets(); targets != nil {
		return targets
	}
	return q.fileTargets()
}

// The aggregate schema is a union. The old tool still owns its parameter
// contract, with a few dispatch-specific names and conditional requirements.
func (t *UseCapabilityTool) describeSearchAction(hit *capabilitySearchResult, match builtinSearchTarget, query string) error {
	args := map[string]any{"action": match.action}
	alias := strings.TrimPrefix(strings.ToLower(query), "tool:")
	if entry, action := capability.FrontedAction(alias); entry == match.name && action == match.action {
		if row, ok := hubActionRows[action]; entry == "session_hub" && ok {
			hit.Description = row
		}
		if target, ok := t.registry.Get(alias); ok {
			for _, p := range tool.SchemaParams(target.Schema()) {
				if p.Required && p.Name != "action" {
					args[p.Name] = "…"
				}
			}
		}
	}
	switch match.name + "." + match.action {
	case "session_hub.send":
		args["to"], args["message"] = "…", "…"
	case "session_hub.delivery_status":
		args["message_id"] = "…"
	case "session_hub.budget":
		args["reason"] = "…"
		hit.OfferCondition, _ = t.offerCondition("extend_research_budget")
		hit.Description = fmt.Sprintf("仅在本轮只读研究预算提醒（nudge）触发、已绑定扩展器且仍有次数时可申请，每轮最多 %d 次。", maxSoftBudgetExtensions)
	case "session_hub.tail":
		args["target"] = "…"
	case "session_hub.purpose":
		args["purpose"] = "…"
	case "session_hub.create":
		args["title"], args["purpose"], args["group"] = "…", "…", "…"
		hit.Description = "创建单个会话时指定 title、purpose 和 group 或 group_id。"
	case "session_hub.card":
		args["card_action"] = "list"
		hit.Description = "card_action 选择 list、get、create 或 update。以下为列表示例。"
	case "lsp.definition", "lsp.references", "lsp.hover":
		args["file"], args["line"], args["symbol"] = "…", 1, "…"
	case "lsp.diagnostics":
		args["file"] = "…"
	case "rename.topic":
		args["topic_id"] = "…"
		hit.Description = "指定 title 和 topic_id 或 contact_id。"
	case "channel.invite":
		args["contacts"] = []string{"…"}
	}
	for k := range args {
		hit.RequiredArguments = append(hit.RequiredArguments, k)
	}
	sort.Strings(hit.RequiredArguments)
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	hit.CallHint = fmt.Sprintf(`{"action":"call","capability_id":%q,"arguments":%s}`, hit.CapabilityID, raw)
	return nil
}

// Keep the catalog's original text for lexical ranking. Intent matching
// alone ignores spacing in Chinese and requires word boundaries in English.
type searchPhrase struct {
	text, compact, words                   string
	find, read, list, child, task, session bool
}

func newSearchPhrase(text string) searchPhrase {
	q := searchPhrase{text: text, compact: strings.ReplaceAll(text, " ", "")}
	words := strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r > 127 })
	q.words = " " + strings.Join(words, " ") + " "
	q.find = q.has("查询", "搜", "找", "检索", "定位", "匹配", "过滤", "筛选", "哪里", "在哪", "lookup", "look up", "look for", "find", "search", "query", "locate", "match", "where", "filter") ||
		q.has("查") && !q.has("查看", "查阅", "检查", "排查", "审查", "调查")
	q.list = strings.HasPrefix(q.compact, "列") || q.has("列出", "列举", "列表", "罗列", "有哪些", "有什么", "都有啥", "清单", "一览", "枚举", "所有", "全部", "遍历", "list", "listing", "enumerate", "all", "which", "what")
	q.read = q.list || q.has("看", "读", "查阅", "调阅", "显示", "获取", "取出", "打开", "浏览", "展示", "打印", "调出", "拉取", "get", "show", "read", "display", "view", "fetch", "retrieve", "open", "check", "browse", "print")
	q.child = q.has("子代理", "子智能体", "子任务", "子助手", "子agent", "subagent", "subagents", "sub agent", "sub agents", "child agent", "worker")
	q.session = q.has("会话", "对话", "聊天", "对方", "协作方", "session", "sessions", "conversation", "conversations", "chat", "chats")
	q.task = q.has("任务", "作业", "工作项", "task", "tasks", "job", "jobs") || q.has("事项") && (q.session || q.has("本轮"))
	return q
}

func (q searchPhrase) has(terms ...string) bool {
	for _, term := range terms {
		if term[0] < 128 {
			if strings.Contains(q.words, " "+term+" ") {
				return true
			}
		} else if strings.Contains(q.compact, term) {
			return true
		}
	}
	return false
}

// For overloaded nouns without an explicit domain, only accept a bare
// object with a lookup verb or generic modifiers. A different qualified
// object (e.g. a paper's citations) is not a code symbol.
var searchModifiers = strings.NewReplacer(
	"帮忙", "", "帮我", "", "请", "", "一下", "", "所有", "", "全部", "", "的", "",
	"查找", "", "查询", "", "搜索", "", "检索", "", "列出", "", "定位", "", "查看", "",
	"查", "", "搜", "", "找", "", "跳转到", "", "跳到", "", "转到", "", "位置", "",
	"find ", "", "search ", "", "show ", "", "list ", "", "go to ", "", "all ", "", "the ", "",
)

func (q searchPhrase) bareObject(terms ...string) bool {
	return slices.Contains(terms, strings.ReplaceAll(searchModifiers.Replace(q.text), " ", ""))
}

func (q searchPhrase) communicationTargets() []builtinSearchTarget {
	contact := q.has("联系人", "联络人", "通讯录", "通信录", "地址簿", "可联系", "可寻址", "contact", "contacts", "address book", "addressable")
	state := q.has("状态", "在线", "离线", "空闲", "闲着", "运行态", "运行中", "活跃", "在不在", "活着", "存活", "running", "online", "active", "status", "busy", "idle", "available") ||
		strings.Contains(strings.ReplaceAll(q.compact, "帮忙", ""), "忙")
	msg := q.has("消息", "信件", "私信", "留言", "句话", "口信", "message", "messages", "note")
	send := q.has("发信", "回信", "传话", "通知", "转告", "捎话", "发送", "发给", "发往", "私信", "留言", "send", "notify", "reply", "message to") ||
		msg && (q.has("传递", "转交", "投递", "捎", "发消息", "发个消息") || (q.child || q.session || contact) && q.has("发"))
	switch {
	case q.has("投递状态", "投递结果", "投递进度", "delivery status", "message status") ||
		msg && q.has("送达", "收到", "状态", "回执", "投递情况", "delivered", "delivery", "receipt"):
		return []builtinSearchTarget{{"session_hub", "delivery_status", "按消息 ID 查询投递结果"}}
	case q.bareObject("判活", "运行态") || (q.session || contact) && (state || q.has("判活")):
		return []builtinSearchTarget{{"session_hub", "status", "查询会话当前的在线和忙闲状态"}}
	case q.has("信箱", "收件箱", "收信", "来信", "未读信", "站内信", "mailbox", "inbox"):
		return []builtinSearchTarget{{"mailbox", "", "查询本会话的协作信箱"}}
	case msg && q.has("已发", "发过", "发的", "历史", "previous", "sent"):
		return q.recallTargets()
	case send && q.child:
		return []builtinSearchTarget{searchChild}
	case send && (q.session || contact):
		return []builtinSearchTarget{searchSession}
	case contact:
		return []builtinSearchTarget{{"session_hub", "contacts", "查询可联系的会话和联系人 ID"}}
	case send && q.bareObject("发送消息", "发消息", "发个消息", "发信", "sendmessage", "sendamessage", "sendmessages"):
		return []builtinSearchTarget{searchChild, searchSession}
	}
	return q.recallTargets()
}

func (q searchPhrase) recallTargets() []builtinSearchTarget {
	switch {
	case q.has("调研", "研究", "research") && q.has("预算", "轮次", "budget", "rounds") && q.has("增加", "延长", "追加", "申请", "扩展", "extend", "increase"):
		return []builtinSearchTarget{{"session_hub", "budget", "申请延长本轮只读研究预算"}}
	case q.has("记忆", "记住", "memory", "memories") && !q.has("ram", "memory usage", "memory leak") && (q.text == "记忆" || q.find || q.read || q.has("回忆", "翻阅", "recall")):
		return []builtinSearchTarget{searchMemory}
	case q.has("聊天记录", "对话记录", "会话记录", "历史对话", "过往对话", "chat history", "conversation history") ||
		q.has("历史", "history") && (q.session || q.bareObject("历史", "history")) ||
		q.session && q.has("以前", "从前", "之前", "过去", "过往", "上次", "past", "previous") && q.find:
		return []builtinSearchTarget{searchHistory}
	case q.session && q.has("尾部", "末尾", "读尾", "最后几条", "最新几条", "tail", "last messages"):
		return []builtinSearchTarget{{"session_hub", "tail", "读取指定会话末尾的对话内容"}}
	case q.compact == "会话" || q.compact == "对话":
		return []builtinSearchTarget{{"list_sessions", "", "列出已保存的会话"}, {"session_hub", "contacts", "查询可以联系的会话"}, searchHistory}
	case q.session && !q.task && (q.read || q.has("会话列表", "对话列表", "saved sessions")):
		return []builtinSearchTarget{{"list_sessions", "", "列出已保存的会话"}}
	}
	return nil
}

func (q searchPhrase) backgroundTargets() []builtinSearchTarget {
	switch {
	case q.has("等待", "等到", "等后台", "等候", "等它", "等一等", "wait", "await") ||
		q.has("等") && q.has("结束", "完成", "跑完", "执行完", "退出"):
		return []builtinSearchTarget{searchWait}
	case q.has("输出", "结果", "日志", "进度", "状态", "回显", "标准错误", "stdout", "stderr", "output", "logs", "results", "progress"):
		return []builtinSearchTarget{searchOutput}
	case q.text == "后台" || q.text == "后台任务":
		return []builtinSearchTarget{searchOutput, searchWait}
	}
	return nil
}

func (q searchPhrase) taskTargets() []builtinSearchTarget {
	switch {
	case q.has("后台", "异步", "background", "async", "job id", "shell id", "job output", "job logs"):
		return q.backgroundTargets()
	case q.has("心跳任务", "计划任务", "定时作业", "cron", "heartbeat") || q.text == "定时" ||
		q.task && q.has("定时", "周期", "定期", "按时", "排程", "计划执行", "scheduled", "recurring", "periodic"):
		return []builtinSearchTarget{searchScheduled}
	case q.has("任务库", "任务数据库", "项目待办", "tasklist", "tl") ||
		q.task && q.has("项目", "工程", "数据库", "编号", "优先级", "project", "database", "priority"):
		return []builtinSearchTarget{searchProject}
	case q.has("待办", "待做", "待处理事项", "todo", "todos", "to do list") ||
		q.task && q.has("当前会话", "本次会话", "本会话", "当前对话", "本轮", "current session", "this session"):
		if q.has("新增", "添加", "写入", "修改", "更新", "删除", "add", "update", "remove") {
			return []builtinSearchTarget{{"todo_write", "", "更新当前会话的待办清单"}}
		}
		return []builtinSearchTarget{searchTodo}
	case q.child || q.task || q.has("agents", "派单", "派活"):
		delegate := q.has("委派", "委托", "派发", "分派", "指派", "分配", "派给", "派个", "派一个", "派任务", "派单", "派活", "交给", "分给", "派出", "delegate", "spawn", "assign", "dispatch")
		parallel := q.has("并行", "同时", "并发", "parallel", "concurrent", "concurrently", "simultaneously")
		switch {
		case parallel && !q.find || delegate && q.has("多个", "多项", "批量", "一批", "几项", "multiple", "several"):
			return []builtinSearchTarget{{"parallel_tasks", "", "并行派发多项只读任务"}}
		case delegate || q.child && q.has("启动", "新建", "创建", "拉起", "开一个", "start", "launch", "create"):
			return []builtinSearchTarget{searchDelegate}
		case q.text == "任务" || q.text == "tasks":
			return []builtinSearchTarget{searchTodo, searchProject, searchDelegate, searchScheduled}
		case q.task && !q.child && (q.list || q.find):
			return []builtinSearchTarget{searchProject, searchTodo, searchScheduled}
		}
	}
	return nil
}

func (q searchPhrase) symbolTargets() []builtinSearchTarget {
	symbol := q.has("符号", "函数", "方法", "变量", "标识符", "类名", "接口", "类型", "代码", "symbol", "function", "variable", "method", "identifier", "class", "type")
	switch {
	case q.has("定义", "声明", "definition", "declaration", "defined", "declared") && (symbol || q.bareObject("定义", "声明", "definition", "declaration")) ||
		symbol && q.find && q.has("实现", "implemented"):
		return []builtinSearchTarget{{"lsp", "definition", "定位代码符号的定义"}}
	case q.has("引用", "references", "usages", "callers", "call sites") && (symbol || q.bareObject("引用", "references", "usages", "callers", "callsites")) ||
		symbol && q.has("调用", "用到", "用过", "使用", "referenced", "used", "calls", "uses"):
		return []builtinSearchTarget{{"lsp", "references", "查找代码符号的引用"}}
	case symbol && q.has("悬浮", "悬停", "签名", "hover", "signature"):
		return []builtinSearchTarget{{"lsp", "hover", "查看符号签名和说明"}}
	case q.has("诊断", "diagnostics") && (symbol || q.has("文件", "file", "lsp")):
		return []builtinSearchTarget{{"lsp", "diagnostics", "查看源文件的语言服务诊断"}}
	}
	return nil
}

func (q searchPhrase) fileTargets() []builtinSearchTarget {
	if targets := q.symbolTargets(); targets != nil {
		return targets
	}
	edit := q.has("改", "替换", "编辑", "修订", "edit", "edits", "modify", "replace", "replacements", "change", "changes")
	switch {
	case q.has("工作树", "worktree", "work tree", "隔离工作区", "隔离工作副本") &&
		(q.text == "工作树" || q.has("新建", "创建", "建立", "开一个", "开个", "建个", "单独开", "另开", "添加", "create", "new", "add", "make", "set up")):
		return []builtinSearchTarget{{"create_worktree", "", "建立独立的 Git 工作树"}}
	case q.has("网页", "网址", "链接", "站点", "url", "web page", "webpage", "website", "http", "https") &&
		(q.read || q.has("抓", "下载", "提取", "访问", "取回", "爬取", "download", "load", "scrape")):
		return []builtinSearchTarget{{"web_fetch", "", "读取指定网址的页面内容"}}
	case edit && !q.has("多个文件", "多文件", "跨文件", "multiple files") &&
		(q.has("多处", "两处", "几处", "多段", "几段", "多个位置", "若干处", "multiple locations", "multiple edits") ||
			q.has("文件", "代码", "文本", "file", "text", "code") && q.has("批量", "多个", "多次", "同时", "multi", "multiple", "several", "many")):
		return []builtinSearchTarget{{"multi_edit", "", "在同一文件内做多处编辑"}}
	case edit:
		return nil
	}
	return q.fileLookupTargets()
}

func (q searchPhrase) fileLookupTargets() []builtinSearchTarget {
	file := q.has("文件", "文档", "file", "files", "filename", "filenames")
	dir := q.has("目录", "文件夹", "当前路径", "directory", "folder")
	location := file || dir || q.has("项目", "仓库", "源码", "代码", "工程", "repo", "repository", "source", "codebase")
	searchText := q.has("文本", "内容", "包含", "含有", "字符串", "文字", "字样", "片段", "关键词", "关键字", "出现", "匹配行", "text", "contents", "content", "containing", "contains", "string", "keyword", "occurrences")
	switch {
	case q.has("文件名", "通配符", "路径模式", "file name", "filename", "filenames", "glob pattern", "wildcard") ||
		file && q.has("名字", "名称", "命名", "后缀", "扩展名", "结尾", "开头", "按路径", "name", "names", "named", "matching", "extension", "ending", "pattern"):
		return []builtinSearchTarget{searchPaths}
	case q.has("全文检索", "全文搜索", "正则", "regex", "regular expression") ||
		searchText && (q.find && (location || q.bareObject("文本", "字符串", "text", "string")) || location && q.has("包含", "含有", "出现", "containing", "contains")) ||
		q.find && q.has("文件里", "文件中", "文件内", "源码", "代码", "codebase", "source code", "in files", "across files"):
		return []builtinSearchTarget{searchContents}
	case dir && (q.read || q.has("下有", "里面", "结构", "目录下", "contents", "tree")) || file && q.list && !q.find:
		return []builtinSearchTarget{{"ls", "", "列出目录下的文件和子目录"}}
	case file && q.read && !q.find:
		return []builtinSearchTarget{{"read_file", "", "读取文件或其中指定的行"}}
	case q.text == "搜索" || q.text == "查找":
		return []builtinSearchTarget{searchContents, searchPaths, searchHistory, searchMemory}
	case q.text == "文件" || file && q.find:
		return []builtinSearchTarget{searchPaths, searchContents}
	}
	return nil
}
