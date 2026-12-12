# 竞品取证：Cyberduck 与 rclone 的大目录列表处理（线B）

- 取证日期：2026-12-12
- 证据分级：A = 官方文档/官方源码（含逐字引文或源码片段）；B = 官方 issue 且有维护者回复；C = 社区帖子/第三方文章；X = 未找到
- 说明：本文档为竞品调研素材，只取证不给建议。源码片段均来自 raw.githubusercontent.com 实际抓取内容。
- 状态：取证完成。Cyberduck 基准 = master `dd745e5`；rclone 基准 = master `ef60470`（均 2026-12-11 抓取）。未找到项见文末清单。

## Cyberduck

仓库 `iterate-ch/cyberduck`，master 分支 commit `dd745e5e81e1977c697c5a522fc26fba3ddbac28`（2026-12-11）。SFTP 实现在 `ssh/` 模块（非 core），底层库 = `com.hierynomus:sshj:0.50.0`（`ssh/pom.xml` 48-50 行，A 级）。

**勘误**：任务背景称「Java/Swing 界面、JTable」——源码实证不符。桌面 UI 实际是：macOS = Cocoa 绑定 `NSTableView`（`osx/src/main/java/ch/cyberduck/ui/cocoa/`），Windows = WinForms + ObjectListView/TreeListView（`windows/src/main/csharp/ch/cyberduck/ui/winforms/BrowserForm.cs`，794 行 `public ObjectListView Browser`）。仓库内无 Swing/JTable 浏览器控件（A 级）。

### Q1 列目录策略：一次性全量聚合，后才分块回调；READDIR 每批大小由服务端决定

- 协议层（sshj 0.50.0，A 级）：`RemoteDirectory.scan()` 在 `while (true)` 循环里反复发 `SSH_FXP_READDIR`，直到服务端回 `STATUS: EOF` 才把聚合好的完整 `List` 返回。每次 READDIR 响应的批次大小（NAME 包里的 count）由服务端决定，客户端不控制。`src/main/java/net/schmizz/sshj/sftp/RemoteDirectory.java`（hierynomus/sshj tag `v0.50.0`）：

```java
List<RemoteResourceInfo> remoteResourceInfos = new LinkedList<>();
while (true) {
    final Response response = requester.request(newRequest(PacketType.READDIR))
            .retrieve(requester.getTimeoutMs(), TimeUnit.MILLISECONDS);
    switch (response.getType()) {
        case NAME:
            final int count = response.readUInt32AsInt();
            ...
        case STATUS:
            response.ensureStatusIs(StatusCode.EOF);
            return remoteResourceInfos;
```

- Cyberduck 层（A 级）：`SFTPListService.list()` 先 `handle.scan(...)` **一次性拿全量**，再用 `ListUtils.partition` 按 `sftp.listing.chunksize`（默认 **20**）切批，每切完一批调一次 `listener.chunk(directory, children)`（传累积列表）。即「收第一批即处理」不成立——scan 全量读完才开始分块通知。`ssh/src/main/java/ch/cyberduck/core/sftp/SFTPListService.java`：

```java
try (RemoteDirectory handle = session.sftp().openDir(directory.getAbsolute())) {
    final List<RemoteResourceInfo> resources = handle.scan(new RemoteResourceFilter() {
        @Override
        public boolean accept(RemoteResourceInfo remoteResourceInfo) {
            return true;
        }
    });
    ...
    for(List<RemoteResourceInfo> list : ListUtils.partition(resources,
            HostPreferencesFactory.get(session.getHost()).getInteger("sftp.listing.chunksize"))) {
        ...
        listener.chunk(directory, children);
    }
```

- 默认值（A 级）：`defaults/src/main/resources/default.properties` 773 行 `sftp.listing.chunksize=20`。
- 消费侧（A 级）：`ListProgressListener.chunk()` 的 javadoc 明确「Notify with latest chunk added to list received from server」，且抛 `ConnectionCanceledException` 表示「Interrupt reading from server if possible」（`core/src/main/java/ch/cyberduck/core/ListProgressListener.java` 26-33 行）。递归传输场景另有增量消费开关：default.properties 172-173 行注释 `# Transfer files while still listing directories instead of determining all files to transfer first` + `queue.download.incremental=true`。

### Q2 元数据时机：READDIR 响应自带属性；符号链接列目录时逐个串行解析（readLink+stat 两次额外往返），无开关

- 协议层（A 级）：sshj scan 解析 NAME 包时每条直接 `response.readFileAttributes()`（见 Q1 代码片段），无逐条 STAT。
- 符号链接（A 级）：`SFTPListService.post()` 对每个 symlink 条目先 `session.sftp().readLink()`，再对目标 `session.sftp().stat()`——在列表主循环里**串行逐条**做，每个 symlink 额外 2 次往返；目标 stat 失败（NotFound/AccessDenied/Interoperability）只 warn 并降级为 file+空属性，readLink 失败则丢弃该条目（`return false`）。无「懒解析/可配置」逻辑：

```java
protected boolean post(final Path file) throws BackgroundException {
    if(file.isSymbolicLink()) {
        ...
        final String link = session.sftp().readLink(file.getAbsolute());
        ...
        final FileAttributes stat = session.sftp().stat(target.getAbsolute());
```

- 其它元数据（权限/timestamp）：列目录响应里没有的走 `SFTPAttributesFinderFeature` 按需 stat（独立 feature，A 级，文件存在：`ssh/src/main/java/ch/cyberduck/core/sftp/SFTPAttributesFinderFeature.java`）。

### Q3 排序与过滤：全部客户端本地做，服务端不排序

- （A 级）排序实现在 core：`AttributedList.filter(comparator, filter)` 内 `filtered.impl.sort(comparator)`（客户端 Java `List.sort`）。`core/src/main/java/ch/cyberduck/core/AttributedList.java` 158-169 行。
- （A 级）macOS 数据源对缓存的**全量列表**套「UI 比较器 + UI 过滤器」产出显示副本：`osx/src/main/java/ch/cyberduck/ui/cocoa/datasource/BrowserTableDataSource.java` 187-190 行 `filtered.put(directory, cache.get(directory).filter(controller.getComparator(), controller.getFilter()))`。
- （A 级）比较器族在 `core/src/main/java/ch/cyberduck/ui/comparator/`（FilenameComparator/SizeComparator/TimestampComparator 等 14 个，`BrowserComparator` 带 ascending+fallback 链）。

### Q4 渲染：两侧都是虚拟化控件（按需取可见行）

- macOS（A 级）：`NSTableView` 数据源按行取值（`BrowserTableDataSource.objectValueForItem`，214 行），AppKit 表视图只向数据源要可见行——虚拟滚动由控件机制承担。
- Windows（A 级）：浏览器控件是 ObjectListView 的 `TreeListView`（`windows/src/main/csharp/ch/cyberduck/ui/winforms/BrowserForm.cs` 794-799 行 `public ObjectListView Browser` / `ModelChildrenGetterDelegate`）。ObjectListView 的虚拟列表基于 WinForms ListView 虚拟模式（只创建可见行项）——此句为第三方库行为，见其官方文档（C 级，未逐页核对，标注推断）。
- 排序/过滤对全量缓存列表执行（Q3），条目数大时每次刷新的排序/过滤本身是 O(n log n) 本地开销。

### Q5 超大目录体验形态：有状态提示、可取消且取消返回部分结果；10 万级目录有失败案例

- 可取消（A 级）：`WorkerCanceledListProgressListener.chunk()` 每批检查 `worker.isCanceled()`，取消即抛 `ListCanceledException(list)`；`ListWorker.run()` 捕获后 `return e.getChunk()`——**取消后已收到的部分列表仍返回/展示**（`core/src/main/java/ch/cyberduck/core/worker/ListWorker.java` 72-75 行，注释 "Return partial directory listing"）。
- 进度提示（A 级）：`ListWorker.getActivity()` 返回 "Listing directory {0}"（状态栏活动文案，ListWorker.java 90-93 行）；chunk 间隔无百分比进度（无总条数已知量）。
- 已知 issue（B 级，官方 issue + 维护者处置）：[#12978](https://github.com/iterate-ch/cyberduck/issues/12978)「CyberDuck: EOF while reading packet. (too many files?)」——用户报告 **+100K images** 的 SFTP 目录列表失败（Listing directory SD_DISK failed，4G/LTE 网络）；维护者 dkocher 打 `help wanted`+`sftp` 标签（2022-03-21），仅要求提交 debug log，无技术回复，挂约 4 年后于 2026-12-10 关闭。
- 相关 issue（B 级）：[#12080](https://github.com/iterate-ch/cyberduck/issues/12080)「SFTP upload wastes time listing directory」——上传前对每目录重复列表拖慢，已关闭（无维护者文字回复）。

### Q6 超时：连接/传输默认 30 秒（可配 5-60），SFTP 包级等待同值；超时抛异常导致整个列表失败

- （A 级）默认值：default.properties 646-648 行 `connection.timeout.seconds=30` / `connection.timeout.min.seconds=5` / `connection.timeout.max.seconds=60`。
- （A 级）应用位置：`SFTPSession.toClient()` 里 `connection.getTransport().setTimeoutMs(timeout); connection.setTimeout(timeout);`（196-198 行）；`login()` 里 `sftp.setTimeoutMs(...)`（278 行）——sshj 每次 READDIR 请求 `retrieve(requester.getTimeoutMs(), MILLISECONDS)` 等待该时长（见 Q1 片段）。
- 超时行为（A 级）：READDIR 超时抛 IOException → `SFTPExceptionMappingService().map("Listing directory {0} failed", ...)`——整个列表调用失败，不返回部分结果（SFTPListService.java 98-100 行）。重试由上层通用重试机制承担（本次未取证到列表专属重试策略）。
- （B/A 级）官方文档：docs.cyberduck.io SFTP 页称可在 `Preferences → Connection → Timeout` 调大超时值（A 级文档指引）。

### Q7 并发：列表路径全串行（单 handle 循环 READDIR + 逐条 symlink stat）；并发配置只存在于传输侧

- （A 级）`SFTPListService.list()` 单个 `openDir` handle、单线程循环、`post()` 逐条串行 readLink/stat——代码内无任何并发构造（见 Q1/Q2 片段）。
- 传输侧并发配置（A 级，与列表无关）：default.properties 229-232 行 `queue.connections.limit=0` / `queue.connections.limit.default=5` / `queue.connections.options=0,1,2,3,4,5,10,15,20`；`queue.transfer.type=concurrent`（158 行）。文件读/写有异步流水线窗口：`sftp.read.maxunconfirmed=64` / `sftp.write.maxunconfirmed=64` / `sftp.write.chunksize=32768`（default.properties 769-771 行，用在 `SFTPReadFeature` 81-84 行）。**未找到任何列表/st 并发可配置项**。

### Q8 官方大目录优化建议：未找到

- （X→部分 A）官方 SFTP 文档页 docs.cyberduck.io/protocols/sftp 无大目录/列表性能章节（2026-12-12 核对）。可调项只有隐藏偏好 `sftp.listing.chunksize`（源码可见，无官方文档说明）与连接超时偏好。changelog 中 "Slow listing of directory contents" 修的是 Backblaze B2 后端（CHANGELOG.md 384 行，关联 trac #14527），非 SFTP。

## rclone

仓库 `rclone/rclone`，master 分支 commit `ef60470c51e7256375de14f0cf7276f2b32e230a`（2026-12-11）。SFTP 后端 = `backend/sftp/sftp.go`（2922 行），底层库 = `github.com/pkg/sftp`（sftp.go 第 3 行包注释 "Package sftp provides a filesystem interface using github.com/pkg/sftp"、第 26 行 import，A 级）。注意：任务背景称「列表经 `fs.List`/`fs.DirEntries` 回调流式产出」——`fs.Fs.List()` 接口本身是**整目录一次性返回** `fs.DirEntries`，无逐条回调；流式只存在于**递归遍历层**（walk.ListR，按目录分块回调）与 **CLI 输出层**（逐条打印）。

### Q1 列目录策略：单目录一次性全量聚合（pkg/sftp 循环 READDIR 至 EOF）；递归遍历层按目录流水

- 后端层（A 级）：`backend/sftp/sftp.go` 1822-1846 行，`Fs.List()` 一次 `c.sftpClient.ReadDir(sftpDir)` 拿全量，循环构建 `entries` 后整体返回：

```go
func (f *Fs) List(ctx context.Context, dir string) (entries fs.DirEntries, err error) {
	...
	c, err := f.getSftpConnection(ctx)
	if err != nil {
		return nil, fmt.Errorf("List: %w", err)
	}
	infos, err := c.sftpClient.ReadDir(sftpDir)
	f.putSftpConnection(&c, err)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fs.ErrorDirNotFound
		}
		return nil, fmt.Errorf("error listing %q: %w", dir, err)
	}
```

- 协议库层（A 级）：`github.com/pkg/sftp` master，`client.go` 398-412 行 `Client.ReadDir` → `OpenDir` + `d.ReaddirContext(ctx, 0)`；`ReaddirContext`（532 行起）内部循环调 `d.c.readdir(ctx, handle, ...)`（每次一个 `SSH_FXP_READDIR` 请求，响应批次大小 `count` 由服务端决定），`n=0` 表示读到 `io.EOF` 为止全量聚合返回 `[]os.FileInfo`：

```go
// readdir sends a single SSH_FXP_READDIR request and appends the entries of
// the reply to buf, or returns io.EOF at the end of the listing. It never
// returns both entries and an error.
func (c *Client) readdir(ctx context.Context, handle string, buf []os.FileInfo) ([]os.FileInfo, error) {
	id := c.nextID()
	typ, data, err := c.sendPacket(ctx, nil, &sshFxpReaddirPacket{
		ID:     id,
		Handle: handle,
	})
```

- 递归遍历层（A 级）：`fs/walk/walk.go` `ListR` 注释明确「It calls fn for each tranche of DirEntries read. Note that these don't necessarily represent a directory」「Note that fn will not be called concurrently whereas the directory listing will proceed concurrently.」「Directories are not listed in any particular order」——递归场景目录间流水，回调内串行分块消费。
- 单目录 + CLI 场景（A 级）：`rclone lsf`/`lsjson` 单目录仍是 ReadDir 聚合完毕后逐条回调输出（见 Q4），不存在「收到第一批 READDIR 就开始处理/输出」。

### Q2 元数据时机：READDIR 响应自带属性；符号链接逐条补 stat（可 `--sftp-skip-links` 跳过）

- 协议库层（A 级）：pkg/sftp `readdir` 解析 NAME 包时每条 `unmarshalAttrs` 直接取属性，无逐条 STAT。
- 符号链接（A 级）：`backend/sftp/sftp.go` List 内联处理，对「非普通文件且非目录」的条目逐条 `f.stat(ctx, remote)`（串行），目的是拿目标的大小和类型；stat 失败保留 symlink 自身元数据继续；`SkipLinks` 打开时直接跳过：

```go
	for _, info := range infos {
		remote := path.Join(dir, f.opt.Enc.ToStandardName(info.Name()))
		// If file is a symlink (not a regular file is the best cross platform test we can do), do a stat to
		// pick up the size and type of the destination, instead of the size and type of the symlink.
		if !info.Mode().IsRegular() && !info.IsDir() {
			if f.opt.SkipLinks {
				// skip non regular file if SkipLinks is set
				continue
			}
			oldInfo := info
			info, err = f.stat(ctx, remote)
			if err != nil {
				if !os.IsNotExist(err) {
					fs.Errorf(remote, "stat of non-regular file failed: %v", err)
				}
				info = oldInfo
			}
		}
```

- 配置项（A 级）：`--sftp-skip-links`（Config: skip_links，默认 false，docs/content/sftp.md 1070-1075 行）。

### Q3 排序与过滤：客户端排序（默认目录列表即排序）；超大目录超阈值自动转磁盘外排

- （A 级）`fs/list/list.go` `DirSorted` 注释「Files will be returned in sorted order」，实现为 `f.List(ctx, dir)` 后 `filterAndSortDir(...)`（客户端过滤+排序）；walk 的非 ListR 路径固定走 `list.DirSorted`（walk.go 350 行 `walk(ctx, f, path, includeAll, maxLevel, fn, list.DirSorted)`）。即 CLI 列目录的输出顺序是**客户端排过序的**，非服务端原始顺序。
- 大目录排序机制（A 级）：`fs/list/sorter.go` 29 行注释「If there are a large number of entries (above `--list-cutoff`), this may be done on disk instead of in memory.」；140 行运行时日志 `"Switching to on disk sorting as more than %d entries in one directory detected"`——单目录条目超阈值自动切换 extsort 磁盘排序。
- 阈值（A 级）：`fs/config.go` 303-305 行 `list_cutoff` Default `1_000_000`，Help "To save memory, sort directory listings on disk above this threshold"。

### Q4 产出方式：CLI 边收边输出（逐条打印）；无 GUI

- （A 级）`cmd/lsf/lsf.go` 264-269 行：`operations.ListJSON(..., func(item) error { ... _, _ = fmt.Fprintln(out, list.Format(item)) ... })`——每条即打印一行。
- （A 级）`cmd/lsjson/lsjson.go` 184-199 行：`operations.ListJSON(..., callback)` 回调里逐条 `write(out)` 输出 JSON（`operations.ListJSON` 在 `fs/operations/lsjson.go` 244-265 行，内部 `walk.ListR` 按目录批回调）。
- rclone 为 CLI 工具，无自带文件浏览器 GUI（`rclone mount`/`serve` 场景经 VFS 暴露给第三方文件管理器，VFS 侧有目录条目缓存——本次未深入取证，标注推断）。
- 列表计数上报（A 级）：`fs/list/list.go` 63 行 `accounting.Stats(ctx).Listed(int64(len(entries)))`。

### Q5 超大目录体验形态：CLI 无进度显示、ctx 可取消；单目录海量条目是官方认领的内存痛点（v1.70 修复）

- 进度（A 级源码行为 + 推断）：lsf/lsjson 为纯输出命令，源码中无进度渲染逻辑；sync/copy 有 stats 统计但列表阶段只报计数。
- 可取消（A 级）：全链路传 `context.Context`；pkg/sftp `ReadDirContext` 注释明确「The passed context can be used to cancel the listing returning all entries listed up to the cancellation.」（client.go 406-408 行）。但 rclone `Fs.List` 收到 ReadDir 错误一律 `return nil, ...`（sftp.go 1842-1846 行）——rclone 层面取消/失败时**不保留部分条目**。
- 已知 issue（B 级，官方 issue 且作者 ncw 多次回复）：[#7974](https://github.com/rclone/rclone/issues/7974)「Excess memory use when syncing millions of files in one directory」（2024-07-25 开，已关）——用户单目录 1 亿文件把内存耗尽；rclone 作者 Nick Craig-Wood（ncw，MEMBER）回复：该问题在 [FAQ](https://rclone.org/faq/#rclone-is-using-too-much-memory-or-appears-to-have-a-memory-leak) 有记载，且「I'm scheduled to implement an out of memory sync later this year which will fix the problem properly」；2025-02-04 发布 `fix-7974-out-of-memory-sync` 测试分支；2025-04-08「I've merged this to master now which means it will be ... released in v1.70」。
- 官方 FAQ（A 级，rclone.org/faq/，2026-12-12 核对）：「The most common cause of rclone using lots of memory is a single directory with millions of files in.」；v1.70 前「has to load this entirely into memory as rclone objects. Each rclone object takes 0.5k-1k of memory.」；缓解 = GOGC 调低（如 `export GOGC=20`）/ v1.70 起超 `--list-cutoff` 自动溢出磁盘 / 新增 `--max-buffer-memory`。另有 wiki 页 [Big-syncs-with-millions-of-files](https://github.com/rclone/rclone/wiki/Big-syncs-with-millions-of-files)（ncw 在 #7974 给出的 workaround，B 级）。
- 相关 issue（C 级，搜索结果未逐一核实正文）：[#6632](https://github.com/rclone/rclone/issues/6632) local 后端大目录列表加速讨论；[#2255](https://github.com/rclone/rclone/issues/2255) ReadDirAll 列表过长（VFS 场景）。

### Q6 超时：连接超时默认 60s（--contimeout）；SFTP 协议包级读取无超时；断线整次列表失败

- （A 级）默认值：`fs/config.go` 131-135 行 `contimeout` Default `60 * time.Second`（"Connect timeout"）；137-141 行 `timeout` Default `5 * 60 * time.Second`（"IO idle timeout"，全局）。
- （A 级）应用位置：`backend/sftp/sftp.go` 1305-1310 行 `sshConfig := &ssh.ClientConfig{ ... Timeout: time.Duration(f.ci.ConnectTimeout), ... }`——只有连接握手超时生效于 SFTP；`grep ci.Timeout` 在 sftp.go 仅此一处，`--timeout`（5m）未被 sftp 后端使用。pkg/sftp 的包级响应等待为阻塞读（无超时参数），即 READDIR 无包级超时。
- 断线行为（A 级）：pkg/sftp `client.go` 424-427 行，transport EOF 映射为 `ErrSSHFxConnectionLost`（注释 "a closed transport is a lost connection, not the end of the listing"）；rclone `Fs.List` 失败返回 `nil, error`，上层按全局重试机制处理（`--low-level-retries` 默认 10，fs_config.go 197-199 行 "Number of low level retries to do"）。
- 连接池空闲回收（A 级）：`--sftp-idle-timeout` 默认 `1m0s`（docs/content/sftp.md 1200-1213 行 "Max time before closing idle connections"）。

### Q7 并发：单目录列表全程串行（单连接单 handle）；并发配置全部服务于传输/校验而非列表

- （A 级）`Fs.List` 单次调用 = 连接池取一条连接 + 单 handle 循环 READDIR + symlink 逐条 stat，代码内无并发构造（见 Q1/Q2 片段）。
- 连接数上限（A 级）：`--sftp-connections` 默认 0（unlimited），文档原文警告「Note that setting this is very likely to cause deadlocks so it should be used with care.」（docs/content/sftp.md 与 sftp.go 470-489 行一致）。
- `--sftp-concurrency`（默认 64）的语义是「The maximum number of outstanding requests for one file」（sftp.go 466-477 行；应用为 `sftp.MaxConcurrentRequestsPerFile(f.opt.Concurrency)`，sftp.go 915 行）——单文件读写流水线，与列目录无关。
- 全局 `--checkers` 默认 8（"Number of checkers to run in parallel"）、`--transfers` 默认 4（fs_config.go 76-84 行）——sync/copy 时多工作线程各自经连接池拿连接间接并行列不同目录；无逐条 stat 并发配置（`--metadata` 场景的逐条 stat 并发度未在本次取证范围内确认，标注推断）。

### Q8 官方大目录优化机制与配置：`--list-cutoff` 磁盘排序（v1.70）、FAQ 认领单目录海量文件为首要内存原因

- （A 级）`--list-cutoff` 默认 1,000,000：「To save memory, sort directory listings on disk above this threshold」（fs_config.go 303-305 行）；实现 = `fs/list/sorter.go` extsort；随 out-of-memory sync 于 v1.70 落地（#7974 ncw 结论，B 级）。
- （A 级）`--fast-list` 默认 false：「Use recursive list if available; uses more memory but fewer transactions」（fs_config.go 298-301 行）——注：SFTP 后端**未注册 ListR feature**（sftp.go 中无 ListR 实现，A 级 grep 证据），该选项对 SFTP 无效，仅对支持 ListR 的后端（如 S3）有意义。
- （A 级）官方 FAQ 大目录内存专节（见 Q5 引文）+ wiki workaround 页。
- sftp.md 官方文档无「大目录列表」专门章节或建议（2026-12-12 核对，标注为「文档未覆盖」）。

## 未找到清单

### Cyberduck
1. **列表专属重试策略**：未找到列表失败后的自动重试逻辑源码位置（重试由通用 BackgroundAction/worker 层承担，本次未取证到具体实现）。Q6 已如实标注。
2. **官方文档级大目录优化建议**：docs.cyberduck.io（含 protocols/sftp 页）无大目录/列表性能章节（2026-12-12 核对）。Q8 记 X。
3. **`sftp.listing.chunksize` 的官方文档说明**：仅存在于源码 default.properties（773 行）与 hidePreferences 类配置文档，无官方文档页面描述该偏好。
4. **ObjectListView 虚拟模式的官方文档逐页核对**：Windows 端「只渲染可见行」的结论基于控件选型（TreeListView/ObjectListView）推断为 C 级，未逐页核对第三方库文档。
5. **#12978 维护者文字回复**：官方 issue 存在且 dkocher 打标签处置（help wanted + sftp），但无技术性文字回复——按分级规则不构成完整 B 级，引用时已注明「仅标签处置」。
6. **可配置的符号链接解析开关**：源码中不存在（post() 无条件解析），非「未找到」而是「确证无此机制」。

### rclone
1. **SFTP 包级读超时**：pkg/sftp 客户端响应等待为阻塞读，无超时参数；`--timeout`（5m）未被 sftp 后端使用——「确证无此机制」而非未找到。
2. **`--metadata` 场景逐条 stat 的并发度**：未在本次取证范围内确认（标注推断）。
3. **rclone mount/serve GUI 的虚拟滚动**：超出 CLI 工具取证范围，未取证。
4. **#6632 / #2255 issue 正文核实**：来自搜索结果，未逐一打开核实正文与维护者回复，引用时标 C 级。
5. **`rclone lsf --sorted` 类排序开关**：cmd/lsjson 与 cmd/lsf 源码中无排序选项（grep 无命中）；排序由 walk/list 层默认执行（`list.DirSorted`），未找到用户可关的排序开关。

### 两家共同
1. **针对「2.5 万~7.4 万条」这一具体量级的官方基准或建议**：均未找到（Cyberduck X；rclone 官方讨论围绕百万级内存问题 #7974，量级不同）。
2. raw.githubusercontent.com 与 jsdelivr 在本机网络不可达（SSL/连接重置），全部源码改经 GitHub contents API（api.github.com）base64 解码获取，内容等价。
