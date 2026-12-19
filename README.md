# cp-self

纯 Go 标准库（0 外部依赖、0 CGO、0 联网调用）实现的轻量级便携 Windows 原生剪切板管理器。

- **便携隔离（免管理员权限）**：所有配置与历史数据仅保存在 `cp-self.exe` 同级目录 `cp-self-data/` 下（可用 `-data <路径>` 覆盖），绝不读写用户目录或注册表；在无管理员权限的 Windows 11 电脑上放入任意可写目录（如 `D:\Tools\cp-self\`）即可运行，如需开机自启可将快捷方式放入 `Win+R` → `shell:startup`。
- **全格式管理**：支持文本、富文本/HTML、图片截图（`CF_DIB`/`CF_DIBV5`/`PNG`，带缩略图、大图预览、另存 PNG）与文件列表（`CF_HDROP`）。

## 离线编译（无需联网、无需管理员权限）

环境要求：`Go 1.21+`（纯标准库零依赖，无需 Visual Studio / MinGW / C 编译器，无需执行脚本文件）。

进入源码根目录后，按终端类型直接执行以下命令即可秒级生成单文件原生 Windows GUI 程序 `cp-self.exe`：

### 方式一：Windows 11 命令提示符（CMD）

```cmd
set CGO_ENABLED=0
set GOPROXY=off
set GOSUMDB=off
go build -trimpath -ldflags "-s -w -H=windowsgui" -o cp-self.exe ./cmd/cp-self
```

### 方式二：Windows 11 PowerShell

```powershell
$env:CGO_ENABLED = "0"
$env:GOPROXY = "off"
$env:GOSUMDB = "off"
go build -trimpath -ldflags "-s -w -H=windowsgui" -o cp-self.exe ./cmd/cp-self
```

### 方式三：Linux / macOS 交叉编译 Windows 程序

```bash
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 GOPROXY=off GOSUMDB=off \
  go build -trimpath -ldflags "-s -w -H=windowsgui" -o build/cp-self.exe ./cmd/cp-self
```

### 运行测试与合规审计（可选）

```bash
go test -v ./...
```

> 合规审计测试自动校验：`go.mod` 零外部依赖、全仓库 Go AST 零网络包导入、零用户目录/注册表访问。
> 若需在本机执行 ~1.8 GB（15,000 条记录）真实磁盘压测（测完自动清理临时文件）：
> - CMD：`set CP_SELF_PERF=1 && go test -v -run TestScale1To2GB .`
> - PowerShell：`$env:CP_SELF_PERF="1"; go test -v -run TestScale1To2GB .`

## 快捷键速查

| 快捷键 | 功能 |
| :--- | :--- |
| `Alt+2`（默认，可自定义） | 全局呼出 / 隐藏主窗口 |
| `↑` / `↓` / `PgUp` / `PgDn` | 移动选中项（`Shift+↑/↓` 或 `Ctrl/Shift+点击` 支持多选） |
| `Enter` / 双击 | 粘贴选中项（多选时自动按换行合并粘贴） |
| `Shift+Enter` | 强制粘贴为纯文本（文件条目粘贴路径文本） |
| `Ctrl+C` / `Ctrl+Shift+C` | 复制选中项（或合并复制多选项）到系统剪切板 |
| `Ctrl+1` ~ `Ctrl+0` | 快捷直贴当前列表前 10 条（配合 `Shift` 纯文本粘贴） |
| `Space`（搜索框为空时） / `F3` | 预览原图或完整正文（预览内 `↑/↓` 或 `Ctrl+↑/↓` 连续切换上下条，`S` 另存 PNG） |
| `Ctrl+R` | 切换搜索模式（通配符布尔 / 纯子串包含 / 正则表达式） |
| `Ctrl+P` | 置顶 / 取消置顶选中项 |
| `Ctrl+E` | 编辑文本内容或为文本/图片添加备注标签 |
| `Ctrl+S` | 选中图片时另存为 PNG 文件 |
| `Ctrl+Del` / `Ctrl+Z` | 删除（支持批量删除）与撤销删除恢复 |
| `Ctrl+,` | 打开热键录制、外观行为与存储清理设置窗口 |
| `Esc` | 依次取消多选 → 清空搜索筛选 → 隐藏窗口 |

## 搜索语法

支持顶部按钮或 `Ctrl+R` 切换 3 种模式：

- **通配符布尔（Wildcard，默认）**：空格隐式 `AND`，支持 `AND` / `OR` / `NOT` / `!`、`"引号短语"`、括号 `(...)`、`*` 和 `?` 通配符。
- **纯子串包含（Contains）**：按字面原样匹配。
- **正则表达式（RegEx）**：采用 RE2 线性正则引擎，默认忽略大小写（可点击 `[Aa]` 切换），支持实时语法错误提示与命中高亮。

常用搜索前缀（可组合使用，如 `/img wechat`、`/f /r error\s+\d+`）：

- `/f <词>`：全文深度搜索（扫描超过 4KB 的完整文本内容）
- `/q <词>`：仅搜索自定义备注标签
- `/r <正则>`：临时按正则表达式搜索（无需切换模式）
- `/img`、`/txt`、`/file`、`/pin`：按图片、文本、文件或仅置顶筛选

> 右键单条文本支持「转换后粘贴」（去首尾空白、合并单行、大小写、JSON 格式化/压缩、URL 解码、提取链接/路径）；右键托盘或 `•••` 菜单支持「临时暂停监听 5 分钟（自动恢复）」。

## 自定义热键与配置

- **图形化录制**：右键系统托盘图标或点击主窗顶部「设置」打开热键设置窗口，点击热键框直接按下目标组合键，点击「保存并生效」立即热更新，冲突时自动提示并安全回滚。
- **配置文件**：位于 `cp-self-data/config.json`，支持自定义全局热键、历史上限、排除进程（默认排除常见密码管理器）、复制正则过滤及终端进程粘贴键（如 `WindowsTerminal.exe`、`cmd.exe`、`powershell.exe`）。

## 导入外部 SQLite 历史库

内置纯 Go 零依赖只读 SQLite 3 流式解析器（支持标准 `Main`/`Data` 双表、多页溢出大 BLOB 及 `-wal` 事务帧），自动将 `CF_DIB`/`CF_DIBV5` 图片压缩为 PNG 并生成缩略图，重复内容自动去重：

- **图形界面导入**：右键系统托盘图标 → 点击「导入 SQLite 历史库 (.db)...」选择 `.db` 文件，后台流式导入完成后弹窗汇报统计结果。
- **命令行导入**：
  ```bat
  cp-self.exe -import "D:\path\to\history.db"
  ```
