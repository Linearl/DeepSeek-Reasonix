package main

// tl1565（G3 打开能力）：附件卡片右键「复制内容」的读侧桥。opener 家族
// （OpenLocalPath / ResolveOpenablePathForTab，任务 944 门禁）的读侧延伸：
// 同一道 open.NormalizeLocalOpenPath + open.OpenTargetPathAllowed 门禁（拒绝可执行
// 目标与 symlink 落点可执行），在此之上只多一个「文本读回」——用户显式
// 点选的附件，内容进的是用户自己的剪贴板，与用资源管理器打开文件复制同权。
//
// 上限与 workspace ReadFileForTab 的 filePreviewLimit（2 MiB）同款：超限
// 诚实报错，不静默截断（截断文本进剪贴板=用户拿到不完整内容还不知道）。
// 二进制探测：起始 8 KiB 内出现 NUL 字节即拒绝——PNG/PDF/DOCX 等按此全部
// 拦下（它们的头几 KB 必含 NUL），纯文本（UTF-8/GBK 等）不含 NUL 放行，
// 编码转码不做（剪贴板语义是「原样文本」，与工作区面板预览同口径）。

import (
)

const readLocalTextFileLimit = 2 * 1024 * 1024 // 2 MiB — same bound as workspace file previews


