// 保留旧站已分享的片段地址；键是新版标题，值是指向同一位置的旧 ID。
export const legacyIds = {
  "index.md": {
    "让多个会话分工-把关键决定留给你": ["reasonix-产品文档"],
    "第一次用-从这里开始": ["从这里开始"],
    tasks: ["核心特性"],
    "常用操作与参考": ["快速链接"],
    "产品宪法-decision-constitution": ["关于本站所文档化的仓库", "四条宪法", "判据表-12-条-日常直接用", "不做清单-n1-n6"],
  },
  "getting-started/install.md": {
    desktop: ["路径-b-桌面端"],
    cli: ["路径-a-cli-tui"],
    vscode: ["路径-c-vs-code-扩展"],
    source: ["路径-d-从源码构建"],
  },
  "changelog/2026-11.md": {
    "2026-11-07": ["2026-11-07-续"],
  },
  "changelog/index.md": { "按月查工程记录": ["分页"] },
  "features/skills.md": {
    workflow: ["fork-开发流程-6-个", "fork-开发流程-7-个"],
    collaboration: ["协作与版本管理-3-个", "协作与版本管理-4-个"],
    engineering: ["通用工程实践-6-个"],
    research: ["调研与分析-3-个"],
    diagnosis: ["自诊断与配置-1-个", "自诊断与配置-3-个"],
  },
  "features/key-features.md": {
    chat: ["跨会话协作-span-class-fnum-103-span-span-class-badge-badge-stable-已转正-span"],
    away: ["自动驾驶-span-class-fnum-101-span-span-class-badge-badge-stable-已转正-span"],
    shortcuts: ["快捷指令-span-class-fnum-311-span-span-class-badge-badge-recommended-推荐-span"],
    wall: ["会话图墙-span-class-fnum-419-span-span-class-badge-badge-recommended-推荐-span"],
    "视图布局": ["视图布局-span-class-fnum-413-span-span-class-badge-badge-recommended-推荐-span"],
    storage: ["存储版本与数据安全-span-class-fnum-701-span-span-class-badge-badge-unstable-未稳定-span"],
    "乐观并行写入": ["乐观并行写入-span-class-fnum-301-span-span-class-badge-badge-recommended-推荐-span"],
    archive: ["冷会话归档-zstd-span-class-fnum-704-span-span-class-badge-badge-optional-可选-span"],
  },
};
