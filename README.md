# PinGo

[![macOS](https://img.shields.io/badge/macOS-14.0%2B-000000?logo=apple)](https://www.apple.com/macos/)
[![Windows](https://img.shields.io/badge/Windows-10%202004%2B%20%7C%2011%20x64-0078D4)](https://github.com/10166/pingo/releases)
[![Go](https://img.shields.io/badge/Go-1.27.5%20(CGO__ENABLED%3D0)-00ADD8?logo=go)](https://go.dev/)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/10166/pingo)](https://github.com/10166/pingo/releases)

PinGo 是适用于 macOS 14+ 和 Windows 10（2004 及以上）/ 11 x64 的截图、标注、贴图与离线 OCR 工具。

- 使用 MyGo v1.0.0-beta.12 原生界面，`CGO_ENABLED=0`，无需 WebView。macOS 从菜单栏操作，Windows 从系统托盘操作。
- **核心闭环**：智能窗口/控件吸附截图 → 就地矢量标注 → 超级贴图（鼠标穿透、透明度、滚轮缩放、贴图内划词复制）→ 离线 OCR 与二维码解析 → 滚动长截图。
- **100% 本地离线**：所有截图、标注、OCR 识别与历史记录均在本地运行，不依赖任何云端服务，MIT 协议开源。

---

## 核心特性

### 1. 智能截图
- **Windows** 通过 DXGI 读取桌面，支持 HDR 桌面映射到 sRGB。无法使用时回退到 GDI。Win32 提供窗口边界，UI Automation 异步识别控件。
- **ScreenCaptureKit 零拷贝冻屏**：基于 macOS 14+ `ScreenCaptureKit` + `IOSurface` 捕捉活动屏幕与多显示器画面。
- **双层边界智能吸附**：结合 `CGWindowList` 窗口边界与 `Accessibility` UI 控件识别（按钮、输入框、侧边栏等），鼠标悬停自动高亮吸附。
- **像素级放大镜与取色器**：实时展示 11×11 像素网格、坐标与选区尺寸，支持 `HEX` / `RGB` / `HSL` 色值复制。
- **精细控制与增强模式**：支持 `1px` 方向键微调选区位置与边界，支持 **3 秒 / 5 秒延时截图** 与 **重复上次选区**。

### 2. 就地矢量标注
- 支持矩形、圆角矩形、椭圆、直线、箭头、自由画笔、半透明荧光高亮笔、马赛克、高斯模糊、文字与序号标注。
- 非破坏性编辑，支持完整的撤销 / 重做（`Cmd+Z` / `Cmd+Shift+Z`）。
- 支持导出为 **PNG**、**JPEG** 与纯 Go 编码的 **WebP**（可选 Retina 2x 像素导出）。

### 3. 超级贴图（Pin）
- 任意数量图片悬浮置顶于桌面最前（支持跨工作区显示），按 `Esc` / `Cmd+W` 快速关闭。
- 支持鼠标滚轮及触控板**双指捏合缩放**（`10%`–`500%`，光标为中心锚点，亦支持 `Cmd+=` / `Cmd+-` / `Cmd+0`）、`Option+滚轮` 透明度调节、**鼠标穿透（Click-Through）**与全局一键显示/隐藏、一键解除全部穿透。
- 长图放大后保持原始比例，可以超出屏幕边界。拖动贴图可查看屏幕外的内容，复制和保存会保留完整图像。
- **贴图内直接划词复制**：在悬浮贴图上按 `Cmd+O` 触发本地 OCR 后，可直接在贴图上拖选文字并 `Cmd+C` 复制；也支持将贴图重新送回标注模式二次编辑。

### 4. 离线 OCR 与条码识别
- Windows 使用系统 OCR 和 gozxing。打开设置中的「OCR 语言」查看可用语言，优先简体中文、繁体中文、英文。缺少语言时请在 Windows 语言选项中安装对应的 OCR 组件。
- 通过 `purego/objc` 直接调用 macOS 原生 `Vision.framework`（Neural Engine 加速），无需下载任何额外 OCR 模型文件。
- macOS 版按需创建截图浮层，连续截图时复用，闲置后释放。启动时，临时进程用程序生成的示例文字预热离线 OCR，完成后退出，不读取屏幕或剪贴板。系统首次编译模型可能需要几十秒。这期间发起的识别会等待准备完成，可按 Esc 取消。实际识别通过本地管道传入选区，识别进程用完即退。
- 支持文字段落智能排版合并、二维码/条形码解析，截图选区与贴图内均可即时识别并复制文本。

### 5. 滚动长截图
- 可框选整个浏览器窗口，再将指针移到网页正文上向下滚动。PinGo 会根据连续画面的变化识别滚动区域，保留固定工具栏、侧栏和底栏。
- 基于帧差分特征匹配与实时重叠拼接，配合轻量级悬浮 HUD 显示拼接帧数、当前总高度与实时预览，支持暂停/继续与随时完成导出。

### 6. 本地历史、原生偏好设置与自动更新
- 内置低内存占用磁盘 LRU 截图历史记录（默认保留最近 30 条，面板关闭时零内存驻留）。
- 原生双栏偏好设置界面，默认跟随系统浅色 / 深色外观（亦支持手动锁定浅色或深色），集中管理快捷键、保存目录、命名模板、导出格式、权限自检与开机自启。
- 支持在应用内检查、下载和安装 **GitHub Releases** 更新。后台可每天、每 3 天或每周检查一次，安装和重启时间由你决定。

---

## 安装与使用

### Windows 安装与便携版

从 [GitHub Releases](https://github.com/10166/pingo/releases) 选择对应版本。以 1.2.1 为例，运行 `pingo-setup-1.2.1-amd64.exe` 安装到当前用户，或解压 `PinGo-v1.2.1-windows-amd64.zip` 后运行 `PinGo.exe`。切换版本前从托盘退出旧版，避免占用全局快捷键。便携版也会在用户配置目录保存设置。

Windows 构建未签名，SmartScreen 可能提示未知发布者。请核实来源和文件名，来源不明时取消运行。

### macOS 下载安装

1. 前往 [GitHub Releases](https://github.com/10166/pingo/releases) 下载对应架构的 DMG（`arm64` 或 `amd64`）。更新器也兼容通用 DMG。
2. 双击打开 DMG 镜像，将 **`PinGo.app`** 拖入 **`Applications`** 文件夹。

### 原地更新

在「偏好设置 → 更新与关于」点击「立即检查」。发现新版本后，点击「下载并安装」。PinGo 会校验更新包签名，完成后可以点击「重启完成更新」，也可以下次启动时再使用新版。重启前请保存需要保留的贴图。设置和截图历史保留在原来的用户目录。

v1.1.3 及更早版本需要手动安装一次带有原地更新功能的版本。如果当前安装位置不可写、Windows 便携版主程序已改名，或发布页缺少对应架构的更新文件，仍可手动下载。macOS 请从「应用程序」启动，避免直接运行 DMG 里的副本。

原地更新保留应用位置和标识符。macOS 会独立检查应用签名，使用临时签名的版本更新后仍可能要求重新授权屏幕录制和辅助功能。

### Gatekeeper 与权限说明

- **首次打开提示处理**：由于当前发行版采用本地 Ad-hoc 签名（未经过 Apple Developer 公证），若 macOS 提示“无法打开”或“已损坏”，请在终端执行以下命令移除隔离属性后重新打开：
  ```zsh
  xattr -cr /Applications/PinGo.app
  ```
### 首次启动与权限引导

首次打开时，PinGo 会检查**屏幕录制**和**辅助功能**。缺少权限时会显示引导页。屏幕录制是截图的必需权限，辅助功能用于在截图时自动吸附按钮和输入框，可以跳过。

1. 点击「前往授权」，直接打开「系统设置 → 隐私与安全性」中对应的权限页面。
2. 打开 PinGo 的开关。如果列表里没有 PinGo，把设置窗口下方的 PinGo 图标拖进列表，再打开开关。也可以从引导页顶部直接拖动应用图标。
3. 切回 PinGo 时会自动检测，也可以点击「重新检测权限」。如果已开启屏幕录制但状态还没更新，点击「重启 PinGo」。

仅缺少辅助功能时，启动引导只显示一次。以后可在「偏好设置 → 权限」中重新打开授权入口。如果屏幕录制权限失效，下次启动或按截图快捷键时会再次显示引导。

---

## 默认快捷键

### 全局快捷键（可在偏好设置中自定义）

| macOS | Windows | 功能 |
| :--- | :--- | :--- |
| `Control + 1` | `Alt + 1` | 智能截图 |
| `Control + 2` | `Alt + 2` | 剪贴板图片悬浮贴图 |
| `Control + 3` | `Alt + 3` | 快捷文字识别（OCR） |
| `Control + 4` | `Alt + 4` | 滚动长截图 |
| `Control + Shift + H` | `Alt + Shift + H` | 显示 / 隐藏全部贴图 |
| `Control + Shift + P` | `Alt + Shift + P` | 解除全部贴图鼠标穿透 |

Windows 从托盘打开历史与设置。macOS 应用菜单快捷键为 `Cmd + Y` 和 `Cmd + ,`。下表中 Windows 使用 `Ctrl` 对应 `Cmd`、`Alt` 对应 `Option`、`Enter` 对应 `Return`。

### 截图覆盖层快捷键

| 快捷键 | 功能 |
| :--- | :--- |
| `Return` / 双击选区 | 复制截图到剪贴板并退出 |
| `Cmd + S` | 保存截图到文件 |
| `P` / `Cmd + T` / `Ctrl + T` / `Ctrl + 2`（Windows 用 `Alt + 2`） | 原地生成悬浮贴图 |
| `Cmd + O` | 对当前选区执行离线 OCR 识别 |
| `C` | 复制当前光标像素色值 |
| `↑` `↓` `←` `→` | `1px` 移动选区位置 |
| `Option + ↑` `↓` `←` `→` | `1px` 调整选区右/下边界尺寸 |
| `Cmd + Z` / `Cmd + Shift + Z` | 撤销 / 重做标注 |
| `Esc` | 立即取消整个截图，无需先框选。拖选、标注、编辑文字或识别文字时也适用 |

### 悬浮贴图窗口快捷键与手势

| 快捷键 / 手势 | 功能 |
| :--- | :--- |
| 鼠标滚轮 / 触控板双指捏合 | 以光标为中心无级缩放贴图（`10%`–`500%`） |
| `Option + 滚轮` | 调节贴图窗口透明度（`10%`–`100%`） |
| `Cmd + =` / `Cmd + -` / `Cmd + 0` | 放大 / 缩小 / 重置贴图至 100% |
| `Cmd + O` | 在贴图内开启 / 关闭实时 OCR 划词 |
| `Cmd + C` | 复制选中的 OCR 文字（或复制贴图图像） |
| `Cmd + W` / `Esc` | 关闭当前贴图（若处于 OCR 划词态则先退出 OCR） |

---

## 项目结构

```text
.
├── cmd/pingo/          # 应用入口、菜单栏托盘、全局热键与主控制器装配
├── internal/
│   ├── core/           # 零外部依赖的共享契约、几何、配置与核心数据结构
│   ├── windows/        # Win32、DXGI、UI Automation 与 WinRT OCR
│   ├── macos/          # 基于 purego/objc 裸调 ScreenCaptureKit / Vision / CG / AX / Metal
│   ├── capture/        # 多屏调度、窗口/控件吸附排序、放大镜与取色
│   ├── stitch/         # 滚动长截图帧差分特征匹配与纵向拼接引擎
│   ├── annotate/       # 非破坏性矢量标注文档、栅格化合图与 PNG/JPEG/WebP 编码
│   ├── ocr/            # OCR 段落智能合并与贴图划词定位缓存
│   ├── app/            # 状态机、配置持久化、权限协调与磁盘 LRU 历史记录
│   └── ui/             # 基于 MyGo Native UI 的覆盖层、工具栏、贴图与设置界面
├── scripts/            # macOS 与 Windows 打包脚本
├── assets/             # 应用图标与 DMG 背景资源
└── docs/
    └── PRD.md          # 产品需求与架构规格文档
```

---

## 从源码构建

### 环境要求

- macOS 14+ 或 Windows 10 2004+ / 11 x64
- Go 1.27.5，执行 `make` 还需 GNU Make 和 sh（Windows 可使用 Git for Windows）。

### Windows 打包（PowerShell）

```powershell
$env:CGO_ENABLED = "0"
make verify
.\scripts\build-windows.ps1
```

脚本生成图标后调用 `go tool mygo build`，在 `dist/windows-amd64/` 输出 NSIS 安装程序、GUI 可执行文件和 ZIP。实机验证命令及性能结果见 [Windows 性能报告](docs/windows-performance.md)。

### macOS 校验与打包

```zsh
# 全量约束检查（零 CGO / 零 WebView）+ go vet + 单元测试 + 编译 + otool 动态库检查
make verify

# 构建 PinGo.app 与 styled DMG 安装包（输出至 dist/PinGo-v1.2.1-arm64.dmg）
make dmg
```

### 发布可原地安装的更新

发布构建通过环境变量 `MYGO_UPDATER_PRIVATE_KEY` 读取与 `mygo.json` 公钥配对的 Ed25519 私钥。私钥应单独备份，禁止提交到仓库或上传到 Release。未提供私钥时仍可本地构建，构建工具不会生成签名更新包。

使用前面的打包命令，在 GitHub 稳定版标签 `v<版本号>` 下同时上传安装包和每个目标平台的两份文件。以 Apple Silicon 为例，文件为 `dist/darwin-arm64/update-darwin-arm64.json` 和 `dist/darwin-arm64/pingo-<版本号>-darwin-arm64.tar.gz`。Intel Mac 和 Windows x64 的目标名分别是 `darwin-amd64` 和 `windows-amd64`。文件名须保持不变。

macOS 的应用签名与更新包签名相互独立。为保持系统识别的应用身份，发布时应持续使用相同团队的 Developer ID Application 签名身份（`APPLE_SIGN_IDENTITY`）和应用标识符 `dev.pingo.app`。设置 `APPLE_NOTARY_PROFILE` 后，打包脚本还会提交 DMG 公证。

---

## 相关文档与开源协议

- [产品需求文档（docs/PRD.md）](docs/PRD.md)
- 感谢 [gozxing](https://github.com/makiuchi-d/gozxing) 提供纯 Go 条码识别。其 MIT 许可及原版 ZXing 的 Apache-2.0 许可见[随附声明](cmd/pingo/gozxing-LICENSE.txt)，Windows 可执行文件也可通过 `PinGo.exe -notices | Out-String` 输出。
- 本项目基于 [MIT License](LICENSE) 开源。
