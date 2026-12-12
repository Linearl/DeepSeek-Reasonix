# 竞品取证：Cyberduck 与 rclone 的大目录列表处理（线B）

- 取证日期：2026-12-12
- 证据分级：A = 官方文档/官方源码（含逐字引文或源码片段）；B = 官方 issue 且有维护者回复；C = 社区帖子/第三方文章；X = 未找到
- 说明：本文档为竞品调研素材，只取证不给建议。源码片段均来自 raw.githubusercontent.com 实际抓取内容。
- 状态：取证进行中（本行将在完成后更新）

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

（取证中）

## 未找到清单

（待汇总）
