# Reasonix 产品文档站

[访问线上文档](https://linearl.github.io/DeepSeek-Reasonix/) · [桌面正式发行页](https://github.com/Linearl/DeepSeek-Reasonix/releases/latest)

首页由 `index.md` 生成。快速开始、功能、参考、疑难排查、更新日志分别对应 `getting-started/`、`features/`、`reference/`、`troubleshooting/`、`changelog/`，关于页由 `about.md` 生成。所有页面使用同一份 `assets/styles.css`。站点无客户端脚本，构建仅用 Node 22 标准库和仓内文件，站标复用桌面端的 `logo-symbol.svg`。

## 构建、测试与预览

在本仓库检出完整源码后执行以下命令，无需安装 npm 依赖。

```sh
cd docs-site
npm test
npm run preview
```

预览使用 Python 3 的本地服务。打开 [与线上前缀一致的首页](http://127.0.0.1:8000/DeepSeek-Reasonix/)，按 Ctrl+C 停止服务。预览在 `dist/DeepSeek-Reasonix/` 下生成文件。部署前用 `npm run build` 重新生成平铺的 `dist/`。三个命令均会清空本目录的旧构建产物。

`DOCS_BASE_URL` 默认值为 `/DeepSeek-Reasonix/`。更换前缀时一并检查 `scripts/build.mjs`、`.github/workflows/docs-site-pages.yml` 和桌面端 `docsSite.ts` 中 F1 与命令面板的目标。启动本地预览时保持默认值。

## 写作与长期链接

- 首行可填 `<!--meta title="标题" desc="一句话说明" navOrder=1 -->`。栏目页按正整数升序展示，无序号的排在后面。有 `index.md` 时使用作者编写的栏目页。
- 支持标题、段落、单层列表、表格、代码块、引用、行内代码、粗体、斜体与链接。表格单元格中勿用竖线。折叠区使用独占一行的 `<details>`、`<summary>标题</summary>` 和 `</details>`，保留徽章和原生视频。不可粘贴脚本或按钮。
- 站内链接写输出页面的相对地址，如 `../features/key-features.html#chat`。长期入口应给标题明确的短 ID，如 `## 聊天视图 {#chat}`。二级标题和有短 ID 的三级标题自动进入目录。特性表第一列的 `fnum` 编号生成 `#f-315` 这类地址。
- 改标题前先检查旧地址。必要时在 `scripts/legacy-ids.mjs` 增加旧片段映射，运行 `npm test`。首页保留 start、tasks、reference 三个注释标记及顺序，标记分别引出首次使用、常用任务与参考区。
- 变更内置技能时，按 `internal/skill/builtincontent/embed.go` 更新 `features/skills.md` 的技能名与计数。权限、下载和恢复步骤核对发行流程及当前桌面源代码。跨端验证进度与源码可用性分开描述。

## 更新日志

每个版本只写一次。每月一份 `changelog/YYYY-MM.md`，H1 后保留一行 `<!-- changelog:counts -->`。日期倒序，同一天归在同一节。日计数、月计数、总览表和正式版链接均由构建生成。无需手填数字。写法如下，示例占位内容须替换。

```md
## YYYY-MM-DD

### v1.2.3-YYYYMMDD-HHMM <span class="vtag vtag-internal">内部包</span>

- 此包改动及对应的说明链接。
```

发布前保持内部包标记。确认正式版与安装包公开后，保留原条目的版本号及前缀，把徽章换成 `<span class="vtag vtag-release">正式 Release</span>`。在标题下一段写一行 `> **升级看点** 读者从上一正式版升级能看到的变化`。保留工程记录。总览页中的 `changelog:public` 与 `changelog:counts` 标记各保留一处。早期正式版单列在 `releases.md`。

构建不联网。确认 GitHub 正式发布及资产上传完成后，在仓库根目录执行下面的只读对照。核对成功后才更新 `changelog/index.md` 中的核对日期。若出现差异，先查明是漏记、误标还是发布未完成。

```sh
gh api --paginate --slurp 'repos/Linearl/DeepSeek-Reasonix/releases?per_page=100' | node docs-site/scripts/changelog.mjs --check-releases
```

## 发布与复核

推送 `main-v2-stable` 上的 `docs-site/**` 变更会触发 `Deploy docs site`。构建中会校验发布记录和站内页面、锚点与资源。部署完成后核对线上 HTML、CSS 与本地一致，检查六个栏目、安装包来源、聊天视图、审批、手机准备及键盘折叠。窄屏检查 320、360、390、768，桌面检查 1366 像素。允许宽表格内部滚动，整页不得横向移动。

本目录是 fork 的唯一 Pages 发布源。旧版 Astro 官网已归档至 `docs/_archive/site/`。恢复旧发布流程前须先解决发布源冲突。
