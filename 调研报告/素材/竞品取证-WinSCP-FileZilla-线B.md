# 竞品取证：WinSCP / FileZilla Client —— 超大目录列目录行为（线 B）

取证日期：2026-12-12。只采公开资料。

**证据分级**：
- **A 级** = 官方文档 / 官方源码（含 URL、原样引文或源码片段）
- **B 级** = 官方 issue / 官方论坛帖且有维护者回复
- **C 级** = 社区帖子 / 第三方文章
- **X 级** = 未找到（明确标注「未找到」）

查证方式：官方文档站（winscp.net/eng/docs、wiki.filezilla-project.org）、官方源码（github.com/winscp/winscp 及 FileZilla 官方源码镜像）直接读取原文；论坛与 issue 标注层级。

---

## WinSCP

源码仓库：https://github.com/winscp/winscp （官方镜像，master 分支，2026-12-12 读取）。

### Q1 列目录策略

**结论：SFTP 协议层循环 READDIR 直到服务器报 EOF，一次性把整个目录收完才交给上层；无分页/加载更多。但收包是流水线式的（发下一包不等上一响应），且每收 10 条触发一次进度回调（GUI 可取消）。有目录缓存（Cache visited remote directories）。**

- 源码（A 级）：`source/core/SftpFileSystem.cpp` `TSFTPFileSystem::ReadDirectory`（master，函数起于约 3573 行）：
  ```cpp
  Packet.ChangeType(SSH_FXP_READDIR);
  Packet.AddString(Handle);

  SendPacket(&Packet);

  do
  {
    ReceiveResponse(&Packet, &Response);
    if (Response.Type == SSH_FXP_NAME)
    {
      TSFTPPacket ListingPacket = Response;

      Packet.ChangeType(SSH_FXP_READDIR);
      Packet.AddString(Handle);

      SendPacket(&Packet);              // 发下一个 READDIR 才去解析上一包 → 流水线
      ReserveResponse(&Packet, &Response);
      ...
      do { ... LoadFile(&ListingPacket, ...) ... FileList->AddFile(...) ... } // 属性来自 SSH_FXP_NAME 包本身
      ...
      if (Total % 10 == 0)
      {
        FTerminal->DoReadDirectoryProgress(Total, ResolvedLinks, isEOF);
        if (isEOF) { ... FTerminal->LogEvent(L"Listing directory cancelled."); ... }
      }
      ...
      else if (Response.Type == SSH_FXP_STATUS)
      {
        isEOF = (GotStatusPacket(&Response, asEOF, false) == SSH_FX_EOF);  // 收到 EOF 才结束
      }
    }
  }
  while (!isEOF);
  ```
  即：整个目录在文件系统层一次读完、全量放入 `TRemoteFileList`，无「按需/增量交付 UI」的结构。
- 缓存（A 级）：`source/core/Terminal.cpp` `TTerminal::ReadDirectory(bool ReloadOnly, bool ForceCache)`（约 3615 行）：
  ```cpp
  if (SessionData->CacheDirectories && FDirectoryCache->HasFileList(CurrentDirectory))
  { ... LoadedFromCache = FDirectoryCache->GetFileList(CurrentDirectory, FFiles); ... }
  ```
  配套官方文档选项（A 级）：https://winscp.net/eng/docs/ui_login_directories
  > "_Cache visited remote directories_, _Cache directory changes_ and _Permanent cache_ checkboxes control directory cache."

### Q2 条目元数据获取时机（含符号链接）

**结论：属性（size/mtime/类型/权限）随 READDIR 的 SSH_FXP_NAME 响应直接携带，列目录不逐条另发 stat。但符号链接例外：默认会「逐个解析」链接（每条链接 READLINK+STAT 两次额外往返）以判断指向文件还是目录；该行为有官方开关 `Resolve symbolic links`（站点高级设置 Directories 页，默认开），官方明确建议链接多时关掉以加速。**

- 属性随 NAME 包携带（A 级）：`source/core/SftpFileSystem.cpp`（同 Q1 代码，`LoadFile(&ListingPacket, ...)` 直接从 READDIR 响应包解析出 `TRemoteFile`）。
- 官方文档明确说明默认解析符号链接且可关闭（A 级）：https://winscp.net/eng/docs/ui_login_directories 原文：
  > "When WinSCP reads directory content, it by default also resolves any symbolic links (symlinks) it finds. Particularly to learn if they point to file or directory. If a directory contains too many symbolic links, it can slow down opening the directory. You may disable the feature by unticking _Resolve symbolic links_ to speed it up."
  > "While WinSCP detects most cyclic links, it can still hang when it encounters more complex symbolic link \"systems\"."
- 解析开关绑定到会话配置与协议能力（A 级）：`source/core/Terminal.cpp`（约 4251 行）：
  ```cpp
  bool __fastcall TTerminal::GetResolvingSymlinks()
  {
    return SessionData->ResolveSymlinks && IsCapable[fcResolveSymlink];
  }
  ```
- 单条链接的解析成本 = 2 个请求（A 级）：`source/core/SftpFileSystem.cpp` `TSFTPFileSystem::ReadSymlink`（约 3780 行）：
  ```cpp
  TSFTPPacket ReadLinkPacket(SSH_FXP_READLINK);
  AddPathString(ReadLinkPacket, FileName);
  SendPacket(&ReadLinkPacket);
  ReserveResponse(&ReadLinkPacket, &ReadLinkPacket);

  // send second request before reading response to first one
  // (performance benefit)
  TSFTPPacket AttrsPacket(SSH_FXP_STAT);
  ...
  ```
  （READLINK + STAT，两条请求流水线发出；注释明说这是性能优化。）

### Q3 排序与过滤在哪侧做

**结论：服务端（SFTP 协议）不支持排序参数，WinSCP 收完全量后客户端本地排序；另有客户端掩码过滤（TFileMasks）在收到列表后本地过滤。**

- SFTP READDIR 无排序参数（协议事实，A 级，RFC draft-ietf-secsh-filexfer）；WinSCP `ReadDirectory` 原样接收（见 Q1 代码，无排序调用）。
- 客户端本地过滤（A 级）：`source/core/Terminal.cpp` `TTerminal::ReadDirectoryListing(UnicodeString Directory, const TFileMasks & Mask)`（约 3789 行起）：
  ```cpp
  FileList = DoReadDirectoryListing(Directory, false);
  if (FileList != NULL)
  {
    ...
    if (!Mask.MatchesFileName(File->FileName, false, &Params))
    {
      FileList->Delete(Index);
    }
  ```
  （mask 过滤发生在列表收完之后。）
- GUI 排序控件源码（A 级）：列表视图排序在 `source/components/DirView.cpp` / `UnixDirView.cpp`（VCL 自绘目录视图，按列排序为本地行为；`DirView.cpp` 仅约 146 行、为薄封装层）。细节实现文件未能完整定位 → **部分 X**。

### Q4 渲染方式

**结论：WinSCP 远程面板用 VCL（C++Builder）自绘目录树/列表控件（TDirView/TUnixDirView，source/components/），未找到「虚拟列表/只渲染可见行」的直接证据；未找到条数上限或截断的证据。**

- 控件文件存在（A 级）：`source/components/` 目录含 `DirView.cpp`、`UnixDirView.cpp`（gh api contents 列表，2026-12-12）。
- 是否虚拟滚动：**X 未找到**（`DirView.cpp` 主体薄、核心在 VCL 运行库私有实现，GitHub 镜像内未检索到 OwnerData/虚拟模式字样；不敢断言，标注未找到）。

### Q5 超大目录（>1 万条）体验形态

**结论：列目录过程中每 10 条回调一次进度（含已解析链接数），GUI 有进度提示且可取消；论坛有大量大目录/慢目录讨论。**

- 进度与取消（A 级）：`source/core/SftpFileSystem.cpp`（Q1 代码内）：
  ```cpp
  if (Total % 10 == 0)
  {
    FTerminal->DoReadDirectoryProgress(Total, ResolvedLinks, isEOF);
  ```
  回调实现（A 级）：`source/core/Terminal.cpp` `DoReadDirectoryProgress`（约 2857 行）→ 触发 `FOnReadDirectoryProgress`（GUI 进度对话框）与 `FOnFindingFile`；`isEOF` 被置位后打印 "Listing directory cancelled."。
- 官方论坛帖 1（B 级，维护者 martin = 作者 Martin Prikryl 回复）：https://winscp.net/forum/viewtopic.php?t=4215 "WinSCP extremely slow to open large directories"。OP 称目录含约 6 万条目，打开极慢；martin 回复（原文转述）：
  > "There's no size calculations taking place while opening a directory."
  > "WinSCP does not retrieve size of subfolders" … "if there are symbolic links, WinSCP resolves them, what can slow down the directory listing significantly."
  并给出取消方式："With SFTP protocol, you can cancel directory loading by pressing Esc"（SCP 协议因实现原因不可取消）。另有用户报告 6.5 万张图片目录加载约 5 分钟。
- 官方论坛帖 2（B 级）：https://winscp.net/forum/viewtopic.php?t=33990 "Directories with many files are hard to work with"（2023-12）。OP 报告数千文件经 VPN "it can take almost a minute to get the list of files"，且列目录阻塞 UI，建议 "could be run in a background thread so that it does not block the UI"；martin 回复称已改进（关联官方 tracker issue 2244：停止用「dummy directory read」保活 FTP 会话）。该帖说明：列目录在 UI 线程执行、期间界面被阻塞（结合 Q1 全量读完才交付的结构）。

### Q6 超时

**结论：默认超时 15 秒（会话级 Server response timeout）；超时不是硬断开——弹窗提供 Abort 选项，等待继续，响应晚到则弹窗自动消失；客户端另可自动重连。**

- 默认值源码（A 级）：`source/core/SessionData.cpp`（master，约 178 行，`TSessionData` 构造函数）：
  ```cpp
  Timeout = 15;
  ```
- 行为官方文档（A 级）：https://winscp.net/eng/docs/ui_login_connection 原文：
  > "By the Server response timeout you define how long should WinSCP wait for an answer from the server before displaying window with option to Abort the connection."
  > "Note that the window does not block the waiting, so when it is displayed and the response is finally received it disappears itself."
  > （另：WinSCP "can automatically reconnect session, if the server is not responding too long."）

### Q7 并发

**结论：SFTP 单通道内做请求级流水线（READDIR 提前发、ReadSymlink 双请求提前发）；文件传输默认单连接串行，可配并行；下载/上传队列深度可用 raw setting（SFTPDownloadQueue/SFTPUploadQueue，默认 32 条 ×32KB）。列目录本身无「并发多通道」配置。**

- READDIR 流水线（A 级）：Q1 代码（`SendPacket` 下一个 READDIR 后才 `ReceiveResponse` 上一包）。
- ReadSymlink 流水线（A 级）：Q2 代码（注释 "send second request before reading response to first one (performance benefit)"）。
- 传输队列官方文档（A 级）：https://winscp.net/eng/docs/faq_slow 原文：
  > "WinSCP can request up to 32 chunks for 32 KB each at once, totaling 1 MB (these are defaults which can be altered with `SFTPDownloadQueue` and `SFTPUploadQueue` raw session settings)."
  > "it by default transfers all files sequentially using a single connection."

### Q8 大目录官方优化建议页

**结论：有两条官方口径——①关闭 `Resolve symbolic links` 加速打开目录；②性能 FAQ（faq_slow）讲传输吞吐与队列参数（不直接针对列目录）。未找到专门「大目录列目录优化」页面。**

- ①（A 级）：https://winscp.net/eng/docs/ui_login_directories （Q2 引文 "You may disable the feature by unticking _Resolve symbolic links_ to speed it up."）
- ②（A 级）：https://winscp.net/eng/docs/faq_slow （Q7 引文；页内还含加密算法选择、压缩、Optimize connection buffer size 等吞吐建议）
- 专门大目录页：**X 未找到**。

## FileZilla Client

源码：官方 git 托管在 git.filezilla-project.org（匿名访问返回 401 Unauthorized，2026-12-12 实测）；本取证使用 GitHub 镜像 **MarekKnapek/FileZilla3**（pushed 2026-03-26，default branch `trunk`，与官方 SVN trunk 同名分支的克隆镜像），以下源码路径均相对 `src/`。

### Q1 列目录策略

**结论：SFTP 层 opendir→readdir 循环直到 SSH_FX_EOF，收完并统一解析后才一次性通知 UI（SendDirectoryListingNotification）；无分页/「加载更多」。目录缓存命中时直接复用旧列表、不发网络请求。**

- 源码（A 级）：`engine/sftp/list.cpp` `CSftpListOpData`（trunk，2026-03 镜像）：
  ```cpp
  else if (opState == list_list) {
      listing_parser_ = std::make_unique<CDirectoryListingParser>(...);
      ...
      sftp_->opendir(this, path);
      return FZ_REPLY_WOULDBLOCK;
  }
  ```
  收到 EOF 时（同文件）：
  ```cpp
  if (code == fz::ssh::sftp::status_code::SSH_FX_EOF) {
      ...
      directoryListing_ = listing_parser_->Parse(currentPath_);
      engine_.GetDirectoryCache().Store(directoryListing_, currentServer_);
      controlSocket_.SendDirectoryListingNotification(currentPath_, false);
      trigger_reset(FZ_REPLY_OK);
  ```
  即：全目录读完 → 一次 Parse → 存缓存 → 单次通知 UI。无「边收边渲染」通道。
- 缓存命中直接用（A 级，同文件 `list_waitlock` 分支）：
  ```cpp
  bool found = engine_.GetDirectoryCache().Lookup(listing, currentServer_, path_, false, is_outdated);
  if (found && !is_outdated && ...)
  {
      controlSocket_.SendDirectoryListingNotification(listing.path, false);
      return FZ_REPLY_OK;
  }
  ```
- 状态提示（A 级，同文件）：`log(logmsg::status, _("Retrieving directory listing..."));`

### Q2 条目元数据获取时机（含符号链接）

**结论：属性（size/mtime）随 READDIR 的 SSH_FXP_NAME 条目直接携带（`e.modified_`/`e.size_`），列目录期间不逐条另发 stat；符号链接也**不**逐个解析——链接类型从 LIST longname 的权限位（首字符 'l'）或 MLSD 的 `os.unix=symlink` fact 纯文本解析出 `flag_link`，零额外往返，链接目标是懒处理。未找到「可配置关闭」的对应项（因为默认就不解析）。**

- 属性随 NAME 条目（A 级）：`engine/sftp/list.cpp` `process_name`：
  ```cpp
  listing_parser_->AddLine(std::move(longname), std::move(name),
      e.modified_ ? *e.modified_ : fz::datetime(), e.size_);
  ```
- 链接类型纯解析、无网络往返（A 级）：`engine/directorylistingparser.cpp`（约 976-981 行）：
  ```cpp
  if (chr == 'd' || chr == 'l') {
      entry.flags |= CDirentry::flag_dir;
  }
  if (chr == 'l') {
      entry.flags |= CDirentry::flag_link;
  }
  ```
  MLSD fact（同文件约 2791 行）：
  ```cpp
  else if (valuePrefix == L"os.unix=slink" || valuePrefix == L"os.unix=symlink") {
      entry.flags |= CDirentry::flag_dir | CDirentry::flag_link;
  }
  ```

### Q3 排序与过滤在哪侧做

**结论：客户端本地排序。SFTP 协议无服务端排序参数；列表控件收到全量后用 std::sort 对索引映射排序。**

- 源码（A 级）：`interface/filelistctrl.cpp` `CFileListCtrl::SortList`（约 298 行起）：
  ```cpp
  std::sort(start, m_indexMapping.end(), SortPredicate(object));
  ```
  另有目录优先排序选项：`const int dirSortOption = options_.get_int(OPTION_FILELIST_DIRSORT);`

### Q4 渲染方式

**结论：虚拟列表。文件列表控件以 `wxLC_VIRTUAL` 创建（wxWidgets 虚拟模式 = 仅对可见行取数据），RemoteListView 即此模板的实例；未找到条数上限或截断证据。**

- 构造（A 级）：`interface/filelistctrl.cpp`（约 255 行）：
  ```cpp
  template<class CFileData> CFileListCtrl<CFileData>::CFileListCtrl(...)
      : wxListCtrlEx(pParent, wxID_ANY, wxDefaultPosition, wxDefaultSize,
        wxTAB_TRAVERSAL | wxLC_VIRTUAL | wxLC_REPORT | wxLC_EDIT_LABELS | ...)
  ```
- 继承关系（A 级）：`interface/RemoteListView.h`（第 16 行）：
  ```cpp
  class CRemoteListView final : public CFileListCtrl<CGenericFileData>, CStateEventHandler
  ```
- 全量 SetItemCount（A 级，filelistctrl.cpp）：`SetItemCount(m_indexMapping.size());`

### Q5 超大目录（>1 万条）体验形态

**结论：官方论坛确认大目录列目录会超过默认 20 秒超时、需多次重试进入；官方 tracker 有「大目录列表视图慢」票（针对本地面板），作者两次归因于用户环境（病毒扫描）并 rejected；FileZilla 自身无文件数上限。**

- 论坛帖（B 级，作者 botg=Tim Kosse 参与）：https://forum.filezilla-project.org/viewtopic.php?t=21489 "Timeout problems with large file folders"（2011-08）。OP：大文件夹打开需 "as many as 5 re-tries to get into the main folder"；贡献者 boco："The default 20 seconds may be too short."，并澄清 FileZilla 的 timeout 是「等服务器活动」的连接超时，大目录 listing 生成耗时是服务器侧问题。
- Tracker（B 级，作者多次回复）：https://trac.filezilla-project.org/ticket/5116 "Slow local list view in directory with many files"（2010 开票）。Tim Kosse 两次以 "Most likely explanation is that you have a broken virus scanner that scans everything before it allows FileZilla to merely query file attributes." 为由 rejected（注意：该票是 local 面板，非 remote）。
- 「显示条数上限」官方论坛口径（C/B 级）：https://forum.filezilla-project.org/viewtopic.php?style=5&t=14886 —— 用户转述主机商称 FileZilla 只能显示约 7000 个文件，论坛认定该说法不实（即客户端无上限）。

### Q6 超时

**结论：默认 20 秒；语义是「连接无活动超时」（inactivity timeout），超时即主动断开连接（DoClose(FZ_REPLY_TIMEOUT)），用户看到错误 "Connection timed out after 20 seconds of inactivity" 并需手动重连（未找到断开后自动等待/自动重连的证据）。**

- 默认值源码（A 级）：`engine/engine_options.cpp`（第 19 行）：
  ```cpp
  { "Timeout", 20, option_flags::normal, 0, 9999, [](int& v)
  ```
- 触发行为源码（A 级）：`engine/controlsocket.cpp` `CControlSocket::OnTimer`（约 527-542 行）：
  ```cpp
  int const timeout = engine_.GetOptions().get_int(OPTION_TIMEOUT);
  if (timeout > 0) {
      fz::duration elapsed = fz::monotonic_clock::now() - m_lastActivity;
      if (!pending_global_async_request_ && (operations_.empty() || !operations_.back()->pending_async_request_) && !opLockManager_.Waiting(this)) {
          if (elapsed > fz::duration::from_seconds(timeout)) {
              log(logmsg::error, fztranslate("Connection timed out after %d second of inactivity",
                  "Connection timed out after %d seconds of inactivity", timeout), timeout);
              DoClose(FZ_REPLY_TIMEOUT);
              return;
          }
      }
  ```
  注意细节：计时基于 `m_lastActivity`（`SetAlive()` 在收到网络活动时刷新）——即列目录期间只要服务器持续回包就不超时；「无字节」超过 20 秒才断。
- 论坛佐证（B 级）：t=21489 中 boco：timeout 默认 20 秒、是「等到服务器活动」的超时；空闲踢人 "is a 100% server setting and can not be influenced by FileZilla in any way"。

### Q7 并发

**结论：SFTP 列目录有固定流水线——opendir 成功后立刻连发 4 个 readdir 再逐个收响应；该数字硬编码，无可配置项。列目录不逐条 stat，故不存在「并发 stat」配置面。**

- 源码（A 级）：`engine/sftp/list.cpp` `process_handle`：
  ```cpp
  CSftpOpData::continuation CSftpListOpData::process_handle(std::string_view handle)
  {
      handle_ = handle;
      // Pipeline requests
      for (size_t i = 0; i < 4; ++i) {
          sftp_->readdir(this, handle_);
      }
      return continuation::next;
  }
  ```
  后续每解析完一个条目按需补发（`process_name` 中 `if (!more) sftp_->readdir(...)`），保持管道满。
- 可配置项：**X 未找到**（流水线深度 4 为字面量硬编码）。

### Q8 大目录官方优化建议页

**结论：未找到。官方 FAQ 无大目录/超时调优条目；wiki 无专门页面。**

- https://wiki.filezilla-project.org/FAQ 经全文检索仅有 "I can't list the contents of any directory on the server or I can't transfer any files"（归因防火墙/路由配置），无性能调优内容（A 级，2026-12-12 读取）。
- 专门大目录优化页：**X 未找到**。

## 未找到清单

### WinSCP
1. **Q4 列表控件是否虚拟滚动**——`source/components/DirView.cpp`/`UnixDirView.cpp` 为薄封装（DirView.cpp 仅约 146 行，主要是图标异步更新队列 `IconUpdateQueue`；核心渲染在 `source/packages/filemng/DirViewInt.pas` 与 VCL 私有实现），GitHub 镜像内未能读到「虚拟列表/owner-data」的直接实现证据。X。
2. **专门的「大目录列目录优化」文档页**——只有 ui_login_directories（关 symlink 解析加速）与 faq_slow（传输吞吐）。X。
3. 列目录进度对话框的独立文档页（进度 UI 是从源码回调 `FOnReadDirectoryProgress` 推断的，未找到文档页）。X（该 UI 存在性为推断）。
4. `SFTPDownloadQueue`/`SFTPUploadQueue` 之外的「列目录并发/深度」可配置项。X。

### FileZilla Client
1. **取消列目录操作**——引擎有取消机制（Reset/trigger_reset），但「界面上有没有列目录取消按钮、用户看到什么」未找到直接文档/源码证据。X。
2. **显示条数上限/截断**——未找到任何上限设置（论坛口径为无上限）。X。
3. **超时断开后的交互**（是否提供重连按钮、自动重试）——未取证到官方文档描述。X。
4. **官方文档（wiki）中 Timeout 默认值的文字版**——wiki 的 Settings 相关页 404/不存在；默认 20 秒以源码 `engine_options.cpp`（A 级）+ 论坛 boco 说法（B 级）为准。X（文档版）。
5. **官方大目录优化建议页**。X。
6. 官方源码 git 匿名访问 401（取证改用 2026-03 镜像 MarekKnapek/FileZilla3，行号与该镜像对应）。备注。

### 两家共同的取证边界
- WinSCP 源码引用基于 github.com/winscp/winscp master（2026-12-12 读取）；FileZilla 源码引用基于 MarekKnapek/FileZilla3 trunk（pushed 2026-03-26）。均为当时快照，后续上游可能变化。
- GitHub code search 对 fork/镜像仓库不索引，部分全仓搜索（如 FileZilla "timed out" 全仓定位）失败，已改为直接读取已知文件路径完成。
