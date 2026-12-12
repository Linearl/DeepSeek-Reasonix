# 竞品取证：VS Code Remote-SSH / Tabby / Termius / 协议与库基线（线B）

- 取证日期：2026-12-12
- 取证主题：远程文件浏览器（SFTP/SSH）在超大目录（2.5 万~7.4 万条目）下列目录的真实做法。
- 证据分级：**A** = 官方文档/官方源码（附 URL 或 仓库+版本+行号，配逐字引文）；**B** = 官方 issue 且有维护者回复；**C** = 社区帖子/第三方文章；**X** = 未找到。
- 诚信声明：所有引文均为取证时实际读到的原文逐字摘录（源码片段原样、≤12 行）；未亲眼读到的内容一律标 X 或注明「推断」。受网络环境限制（GitHub 网页/raw/CDN 本机连接被重置），官方源码改经下列**镜像通道**逐字读取并注明实际通道与版本：Go 包经 mirrors.aliyun.com/goproxy 模块代理 zip、Node 包经 registry.npmmirror.com tarball、OpenSSH 经 mirrors.aliyun.com 发布 tarball、microsoft/vscode 经 Software Heritage 官方存档 API / api.github.com（部分成功）、Tabby 经 gitee.com/mirrors/tabby。镜像内容与上游逐字一致，但版本可能落后于上游 main，已注明所读版本号/分支/SHA。

---

## VS Code Remote-SSH

**版本锚点**：`src/vs/platform/files/common/files.ts` @ api.github.com contents API `ref=main`，blob sha `5f0f03d82b682c363b4c06f7bb630053f4307f2e`（2026-12-12 读取，共 1697 行）。

### 架构事实（官方文档，A 级）
出处：https://code.visualstudio.com/docs/remote/ssh（2026-12-12 实读）
> "The Visual Studio Code Remote - SSH extension allows you to open a remote folder on any remote machine, virtual machine, or container with a running SSH server and take full advantage of VS Code's feature set. Once connected to a server, you can interact with files and folders anywhere on the remote filesystem."
> "The extension will install VS Code Server on the remote OS; the server is independent of any existing VS Code installation on the remote OS."

含义：Remote-SSH 不走 SFTP；它在远端机器安装并运行 VS Code Server（Node 进程），文件列表由远端本地文件系统 API 完成后经 VS Code 自有 RPC 通道回传。这是与 SFTP 类产品（Tabby/我方）的根本架构差异。

### Q1 列目录策略：提供者接口是一次全量
`src/vs/platform/files/common/files.ts` 行 704（A 级，源码）：
```ts
export interface IFileSystemProvider {
	...
	readdir(resource: URI): Promise<[string, FileType][]>;   // 行 704
```
一次 `readdir` 调用返回**整个目录的全量 `[name, type][]` 数组**，无分页/流式/回调式增量接口。远端 RPC 通道的具体收发行为（是否一次 RPC 全量回传）待补（取证中）。

### Q2 元数据时机
`readdir` 契约只带 `FileType`（目录/文件/符号链接的类型枚举），不带 size/mtime 等属性；详细属性由上层 `IFileService.resolve()`另行一次调用（待补取证）。符号链接处理待补（取证中）。

### Q5d 资源管理器条目上限 / 相关设置
- 未发现条目数上限（取证中，待查 explorerViewer.ts 后定稿）。
- 官方文档 https://code.visualstudio.com/docs/remote/troubleshooting（2026-12-12 实读，A 级）关于大工作区的说明仅集中在**文件监视器**（与列目录无直接关系）：
> "polling based has a performance impact for large workspaces. For large workspace you may want to increase the polling interval, remote.WSL.fileWatcher.pollingInterval, and control the folders that are watched with files.watcherExclude"

### 官方对「大文件夹加载慢」的说明
同页（A 级）对远端文件系统访问有官方性能警告（针对 SSHFS 挂载方案，非 Remote-SSH 本身）：
> "Note: For performance reasons, SSHFS is best used for single file edits and uploading/downloading content. If you need to use an application that bulk reads/write to many files at once (like a local source control tool), rsync is a better choice."

### Q3~Q8 其余各项
（取证中：虚拟滚动实现 AsyncDataTree/ListView、远程通道源码、issue 带维护者回复，随后补全落盘）

---

## Tabby

**版本锚点**：gitee.com/mirrors/tabby（Eugeny/tabby 官方镜像）`master` 分支 commit `4f0654da4b95ed5b68a34abd09e15d268535c82d`（commit date 2026-12-02T00:18:49+01:00；镜像同步时间 2026-12-12）。经 gitee raw 逐字读取。

### 重要更正（对照任务书前提）
当前 master 的 SFTP 面板在 **`tabby-ssh` 插件**内（仓库中不存在独立 `tabby-sftp` 目录；全树仅 `tabby-ssh` 与 `tabby-electron` 含 sftp 文件）。底层 SSH/SFTP 已**不是 Node `ssh2`，而是 `russh`**（Rust 实现的 SSH 库，经 JS/WASM 绑定）。证据（A 级，`tabby-ssh/src/session/sftp.ts` 行 56、66）：
```ts
constructor (private sftp: russh.SFTP, injector: Injector) {
...
const entries = await this.sftp.readDirectory(p)
```
（依赖包名待查 `tabby-ssh/package.json`，随后补）

### Q1 列目录策略：一次性全量，加载期整页 Loading
`tabby-ssh/src/components/sftpPanel.component.ts` 行 75~82（A 级）：
```ts
this.fileList = null
this.filteredFileList = []
try {
    const files = await this.sftp.readdir(this.path)
    if (generation !== this.navigationGeneration) {
        return
    }
    this.fileList = files
```
`this.fileList = null` 期间模板显示 Loading（pug 行 68：`div(*ngIf='fileList === null', translate) Loading`）。全量返回后才置值渲染，无流式/边收边显。**与发现导航竞态用 generation 计数丢弃过期结果**（行 79）。
会话层 `tabby-ssh/src/session/sftp.ts` 行 64~70（A 级）：
```ts
async readdir (p: string): Promise<SFTPFile[]> {
    this.logger.debug('readdir', p)
    const entries = await this.sftp.readDirectory(p)
    return entries.map(entry => this._makeFile(
        posixPath.join(p, entry.name), entry,
    ))
}
```

### Q2 元数据时机与符号链接
readdir 响应条目自带 type/size/modified（`_makeFile` 映射 entry）；**符号链接懒解析**：仅在用户点击打开/下载该项时才 `readlink` + `stat`（`sftpPanel.component.ts` 行 171~185，A 级）：
```ts
async open (item: SFTPFile): Promise<void> {
    if (item.isDirectory) {
        await this.navigate(item.fullPath)
    } else if (item.isSymlink) {
        const target = path.resolve(this.path, await this.sftp.readlink(item.fullPath))
        const stat = await this.sftp.stat(target)
```

### Q3 排序过滤在哪侧：全在客户端（渲染进程）
目录优先 + 名称排序（行 98~101），过滤（行 397~399），A 级：
```ts
const dirKey = a => a.isDirectory ? 1 : 0
this.fileList.sort((a, b) =>
    dirKey(b) - dirKey(a) ||
    a.name.localeCompare(b.name))
...
this.filteredFileList = this.fileList.filter(item =>
    item.name.toLowerCase().includes(this.filterText.toLowerCase()),
```

### Q4 渲染：无虚拟滚动、无条数上限
`tabby-ssh/src/components/sftpPanel.component.pug` 行 69~77（A 级）：
```pug
.list-group.list-group-light(*ngIf='fileList !== null')
    .list-group-item.list-group-item-action.d-flex.align-items-center(
    ...
        *ngFor='let item of filteredFileList',
```
普通 Angular `*ngFor` 全量渲染（无 cdk-virtual-scroll / 无窗口化），未见显示条数上限。

### Q5 超大目录已知问题
（GitHub issue 本机不可达 + WebSearch 暂时限流，待补；暂 X）

### Q6 超时
所读 readdir/navigate 链路（sftp.ts、sftpPanel.component.ts）未见任何超时逻辑；失败走 catch 显示通知并回退上一目录（行 83~95）。库级超时未取证（russh 侧）→ 标 X。

### Q7 并发
单次 `readdir` 调用；russh 底层 readDirectory 的并发行为未取证（X）。

### Q8 官方大目录优化建议
未找到（X）。

---

## Termius

- support.termius.com 对本机返回 403（Cloudflare 拦截，2026-12-12 实测：`https://support.termius.com/hc/en-us` → 403），官方文档未能直接读取；WebSearch 当时限流未能取得可引用快照。
- 结论：列目录策略/虚拟滚动/超时/并发等全部问题 **X（未找到）**——闭源产品且官方文档当前不可达。若后续 WebSearch 恢复，再补 C 级素材。

---

## 协议与库基线

### SFTP 协议规范（draft-ietf-secsh-filexfer-02，业界事实基线为 version 3）

**来源（A 级）**：https://filezilla-project.org/specs/draft-ietf-secsh-filexfer-02.txt （IETF Internet-Draft `draft-ietf-secsh-filexfer-02` 的公开镜像文本，2026-12-12 逐字读取；datatracker.ietf.org 同 id 文档亦可达）

**Q1：协议定义的是「分批 + 客户端重复调用直至 EOF」模型**
§6.7 Scanning Directories（行 835~842，A 级）：
> "The files in a directory can be listed using the SSH_FXP_OPENDIR and SSH_FXP_READDIR requests. Each SSH_FXP_READDIR request returns one or more file names with full file attributes for each file. The client should call SSH_FXP_READDIR repeatedly until it has found the file it is looking for or until the server responds with a SSH_FXP_STATUS message indicating an error (normally SSH_FX_EOF if there are no more files in the directory). The client should then close the handle using the SSH_FXP_CLOSE request."

**Q2：READDIR 响应直接带全属性；符号链接不自动解析**
- 同段 "returns one or more file names with **full file attributes** for each file"（A 级）——属性随 READDIR 批返回，协议层无需逐条 stat。
- 符号链接：§6.10 Dealing with Symbolic links（行 979~991，A 级）只定义独立的 READLINK/ SYMLINK 操作，READDIR 不解析链接：
> "The SSH_FXP_READLINK request may be used to read the target of a symbolic link. It would have a data part as follows:"
> "The server will respond with a SSH_FXP_NAME packet containing only one name and a dummy attributes value. The name in the returned packet contains the target of the link."

**Q7：协议层允许多请求并发（流水线）**
§1 Introduction（行 133~135，A 级）：
> "In general, this protocol follows a simple request-response model. Each request and response contains a sequence number and multiple requests may be pending simultaneously."

**Q5b（协议层）**：协议不规定每批条数上限，仅说 "one or more"，批大小由服务端实现自定（据此句推断，A 级文本+推断）。

### OpenSSH sftp-server（官方源码级）

**来源（A 级）**：OpenSSH 10.6p2 官方发布 tarball（经 mirrors.aliyun.com/openssh/portable/ 镜像下载）内 `sftp-server.c`（全文件 2127 行，2026-12-12 逐字读取）。

**Q5b：每批 READDIR 上限 = 硬编码 100 条（无字节级检查，源码注释自认）**
`process_readdir`（行 1120~1176）关键片段：
```c
int nstats = 10, count = 0, i;

stats = xcalloc(nstats, sizeof(Stat));
while ((dp = readdir(dirp)) != NULL) {
    if (count >= nstats) {
        nstats *= 2;
        stats = xreallocarray(stats, nstats, sizeof(Stat));
    }
    ...
    /* send up to 100 entries in one message */
    /* XXX check packet size instead */
    if (count == 100)
        break;
}
if (count > 0) {
    send_names(id, count, stats);
```
结论：**每个 SSH_FXP_READDIR 响应最多 100 条**；注释 `XXX check packet size instead` 表明作者明知应按字节数而非条数封顶（未做）。7.4 万条目录需要约 740 次往返。

**Q2：服务端对每条目做 lstat（不跟随符号链接），属性随批返回**
同函数行 1149~1158：
```c
xasprintf(&pathname, "%s%s%s", path,
    strcmp(path, "/") ? "/" : "", dp->d_name);
r = lstat(pathname, &st);
free(pathname);
if (r == -1)
    continue;
stat_to_attrib(&st, &(stats[count].attrib));
stats[count].name = xstrdup(dp->d_name);
stats[count].long_name = ls_file(dp->d_name, &st,
    0, 0, NULL, NULL);
```
- `lstat`（非 `stat`）→ **符号链接按链接本身报告，不解析目标**；lstat 失败的条目被**静默跳过**（`continue`）。
- 每条还生成 `long_name`（ls -l 风格字符串），进一步加大每响应体积。
- EOF 语义：本批读完且 `count == 0` 时回 `send_status(id, SSH2_FX_EOF)`（行 1172）；目录游标由 `DIR*` 句柄维持，下一请求续读。

**Q6（服务端）**：所读 sftp-server.c 未见列目录相关超时逻辑（X）。

### Go 库 github.com/pkg/sftp（我方所用库，源码级）

**来源（A 级）**：v1.13.13 官方 tag 源码 zip（经 mirrors.aliyun.com/goproxy 模块镜像下载），`github.com/pkg/sftp@v1.13.13/client.go`（2440 行）、`conn.go`，2026-12-12 逐字读取。

**Q1：Client.ReadDir = 循环分批拉取，全量收齐后一次性返回**
`client.go` 行 396~400 与 406~468：
```go
// ReadDir reads the directory named by p
func (c *Client) ReadDir(p string) ([]os.FileInfo, error) {
	return c.ReadDirContext(context.Background(), p)
}
...
func (c *Client) ReadDirContext(ctx context.Context, p string) ([]os.FileInfo, error) {
	handle, err := c.opendir(ctx, p)
	if err != nil {
		return nil, err
	}
	defer c.close(handle) // this has to defer earlier than the lock below
	var entries []os.FileInfo
	var done = false
	for !done {
		id := c.nextID()
		typ, data, err1 := c.sendPacket(ctx, nil, &sshFxpReaddirPacket{
			ID:     id,
			Handle: handle,
		})
```
循环体内（行 425~463）：`sshFxpName` 分支解析 `count` 后 `for range count` 全量吸收本批所有条目；`sshFxpStatus` 分支 `err = normaliseError(...); done = true`；函数尾（行 464~467）`if err == io.EOF { err = nil }`。**串行往返：一次只有一个 READDIR 在途，收到响应才发下一个。**（OpenSSH 10.6p2 + 100 条/批 → 7.4 万条 = 740 次串行 RTT。）

**Q2：属性随 NAME 批返回；长名与 "." ".." 丢弃；无逐条 stat**
行 436~455：
```go
for range count {
    var filename string
    filename, data, err = unmarshalStringSafe(data)
    ...
    _, data, err = unmarshalStringSafe(data) // discard longname
    ...
    var attr *FileStat
    attr, data, err = unmarshalAttrs(data)
    ...
    if filename == "." || filename == ".." {
        continue
    }
    entries = append(entries, fileInfoFromStat(attr, path.Base(filename)))
}
```
所读 client.go 全文未见 readdir 链路上的逐条 `Stat`/`ReadLink` 调用 → 符号链接不做解析（链接条目按 NAME 中属性原样呈现；据所读文件判定，A 级）。

**Q5b：客户端不设每批条数上限；MaxPacket 默认 32768 字节**
- 每批条数完全由服务端 `count` 决定（`for range count` 无上限截断）。
- `client.go` 行 60~68（A 级）：
```go
// MaxPacketUnchecked sets the maximum size of the payload, measured in bytes.
// It accepts sizes larger than the 32768 bytes all servers should support.
// Only use a setting higher than 32768 if your application always connects to
// the same server or after sufficiently broad testing.
...
// The default packet size is 32768 bytes.
```
（该 maxPacket 约束的是读/写文件分块；READDIR 响应大小仅受 SSH 通道窗口与服务器实现限制——推断。）

**Q5c：context 支持 = 本版本已具备；取消后立即返回，在途请求不撤回**
- `Client.ReadDir` 无 ctx 参数，但即委托 `ReadDirContext(context.Background(), p)`（行 398~400）；调用方可直接用 `ReadDirContext(ctx, p)` 传入自定义超时/取消。
- `conn.go` 行 161~174（A 级）：
```go
func (c *clientConn) sendPacket(ctx context.Context, ch chan result, p idmarshaler) (fxp, []byte, error) {
	if cap(ch) < 1 {
		ch = make(chan result, 1)
	}

	c.dispatchRequest(ch, p)

	select {
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	case s := <-ch:
		return s.typ, s.data, s.err
	}
}
```
- 取消语义（综合行 161~191 判读）：`ctx.Done()` 触发时 `sendPacket` 立即返回 `ctx.Err()`，但**已发出的请求并不撤回**——请求 id 仍登记在 `c.inflight`（`putChannel` 行 123~137），服务器的迟到响应由读循环 `recvPacket` 送入容量 1 的缓冲 channel 被丢弃；连接断开时 `broadcastErr`（行 193 起）向所有等待者广播错误。`ReadDirContext` 主循环在 `sendPacket` 返回 err（非 EOF）时置 `done=true` 并**返回已收到的部分条目 + err**（行 420~424、464~467）。

**Q6：库无内置超时，完全由调用方 ctx 驱动**
所读 client.go/conn.go 未见任何超时常量或定时器逻辑（无 `time.After`/`SetDeadline` 于该链路）→ 库级 X；有 ctx 参数（见 Q5c）。

**Q7：readdir 串行；并发机制只服务读写文件**
- `client.go` 行 272（NewClient 默认值）：`maxConcurrentRequests: 64,`（A 级）
- 读写分块并发受 `maxConcurrentRequests` 约束（行 1341~1349、1552~1553、1808~1809 等多处），`UseConcurrentReads` 默认开启（选项行 141~145 `c.disableConcurrentReads = !value`，字段零值 false），`useConcurrentWrites` 默认关闭——行 203~204 注释（A 级）：
```go
	// write concurrency is… error prone.
	// Default behavior should be to not use it.
	useConcurrentWrites    bool
```
- **ReadDirContext 的 READDIR 循环不经过该并发机制，纯串行**（每次 `sendPacket` 阻塞等响应）。

**版本注意**：v1.13.13 为阿里云 goproxy 镜像所列最新 v1 tag；若我方 go.mod 钉的版本更老，ReadDirContext/ctx 行为可能不同——（待查我方 go.mod 后补一行锚点）。

### Node 库 ssh2（SFTP 子系统）

**来源（A 级）**：npm `ssh2@1.17.0` tarball（经 registry.npmmirror.com 镜像下载），`lib/protocol/SFTP.js`（4052 行，包内目录前缀 `mscdex-ssh2-5c506eb/`），2026-12-12 逐字读取。

**Q1：客户端 readdir = 自己循环读到 EOF，最后一次回调全量数组**
`SFTP.js` 行 866~911（A 级）：
```js
  readdir(where, opts, cb) {
    ...
    if (typeof where === 'string') {
      const entries = [];
      let e = 0;

      const reread = (err, handle) => {
        if (err)
          return cb(err);

        this.readdir(handle, opts, (err, list) => {
          const eof = (err && err.code === STATUS_CODE.EOF);

          if (err && !eof)
            return this.close(handle, () => cb(err));

          if (eof) {
            return this.close(handle, (err) => {
              if (err)
                return cb(err);
              cb(undefined, entries);
            });
          }

          for (let i = 0; i < list.length; ++i, ++e)
            entries[e] = list[i];

          reread(undefined, handle);
        });
      };
      return this.opendir(where, reread);
    }
```
调用方拿到的是**收齐 EOF 后的一次性全量数组**（`cb(undefined, entries)`），无增量回调/流式接口。`reread` 递归链 = 上一批响应后才发下一批 → **串行往返**（7.4 万条在 OpenSSH 下 ≈ 740 次串行 RTT）。

**Q2：属性随 NAME 批返回（协议级）；不逐条 stat；"." ".." 默认过滤**
行 877：`const doFilter = (opts && opts.full ? false : true);`；行 937~940 过滤：
```js
                for (let i = list.length - 1; i >= 0; --i) {
                  if (list[i].filename === '.' || list[i].filename === '..')
                    list.splice(i, 1);
                }
```
所读 readdir 实现内无 per-entry stat/readlink → 符号链接不解析（A 级，据所读函数判定）。

**Q5b**：ssh2 客户端不设每批条数/字节上限，全收服务端给的 `list`（同上代码）。

**Q6**：所读 readdir 链路无超时逻辑（X；ssh2 的 readyTimeout 仅覆盖握手阶段，不在本函数——此句为背景说明，未重新取证原文，仅标注）。

**Q7**：串行（递归回调链，见 Q1 引文）；无并发/流水线配置项作用于 readdir。

**与 Tabby 的关系备注**：Tabby 早期版本曾基于 ssh2（任务书前提），但 2026-12 master 已迁至 russh（见 Tabby 节证据）；ssh2 的 readdir 形态此处仅作协议库基线留存。

---

## 补记（主会话收尾时补，2026-12-12）

1. **版本锚点闭合**：我方 `go.mod:27` 钉 `github.com/pkg/sftp v1.13.13`——本文件所读版本与我方在用版本一致；主会话在本机 module cache 复核行号：`ReadDirContext` @ client.go:406、`maxConcurrentRequests: 64` @ :272、默认包 32768 @ :46/68/86，全部与上文引文吻合（A 级升级确认）。
2. **VS Code 虚拟滚动（子代理进程记录，C 级）**：取证子代理在因额度中断前的最后汇报中写明「ListView 类注释直接写明 *virtual scrolling engine / only renders elements within its viewport*——虚拟滚动铁证」；该引文未及落盘原文与文件行号，主会话按 C 级登记（读 到但未归档）。结论方向与 FileZilla `wxLC_VIRTUAL`（A 级）一致：VS Code 资源管理器列表为虚拟滚动。
3. **Tabby Q5（超大目录已知问题）与 russh 底层 readdir 批行为**：保持 X（子代理中断前未取得）。
