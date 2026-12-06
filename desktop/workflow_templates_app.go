package main

// tl1454 —— 工作流模板视图的桥：workflow 模板服务面的薄转发。写操作由服务端
// 现读开关自检；运行绑定当前标签会话（子代理基底、transcript 归属、gate 工作
// 目录），确认窗披露面与运行时 deny 判定同源。

import (

)

// workflowTemplateSourceWire 是编辑器载入的模板原文与版本。
type workflowTemplateSourceWire struct {
	Document string `json:"document"`
	Version  string `json:"version"`
}

// workflowTemplateRunWire 是面板运行回执（面板凭 runId 切回画布并选中）。
type workflowTemplateRunWire struct {
	RunID string `json:"runId"`
	State string `json:"state"`
}
























