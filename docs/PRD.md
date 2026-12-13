# 产品需求文档（PRD）：PinGo — 基于 MyGo 的 macOS 与 Windows 原生截图与贴图工具

| 文档属性 | 内容 |
| :--- | :--- |
| **项目名称** | **PinGo**（开源仓库 / 命令名：`pingo`） |
| **文档版本** | v1.3（双平台适配） |
| **更新日期** | 2026-12-13 |
| **目标平台** | macOS 14+（arm64 / amd64），Windows 10 2004+ 与 Windows 11（x64） |
| **核心技术栈** | MyGo v1.0.0-beta.12 Native UI，CGO_ENABLED=0。macOS 使用 purego / Objective-C，Windows 使用 Win32、COM 和 WinRT |
| **开源与分发** | MIT，GitHub Releases 分发 DMG、Windows NSIS 安装程序和便携 ZIP |
| **产品定位** | 极低内存占用（待机 ≤ 20 MB，零 WKWebView 负担）+ 极高响应速度（< 16 ms 单帧瞬开）+「截图 → 标注 → 超级贴图 → 离线 OCR → 滚动长截图」完整闭环的双平台原生效率工具 |

---

## 1. 竞品调研与产品定位

### 1.1 标杆竞品深度拆解：PixPin

**PixPin**（Pixel Pin）是近年来口碑极佳的全能型截图与贴图工具，核心设计围绕「**截图、处理、参考、复用**」的无缝闭环展开：

- **核心产品闭环**：全局快捷键唤起截图 → 自动吸附窗口/UI 控件边界 → 就地矢量标注 → 一键生成悬浮贴图（Pin）→ 贴图内直接划词复制（OCR）→ 滚动长截图 / 动图录制。
- **核心亮点与用户口碑点**：
  1. **窗口与元素智能识别**：鼠标悬停即可精准框选窗口乃至内部按钮/面板边界，配合局部放大镜与取色器大幅降低微调成本。
  2. **极强的「贴图（Pixel Pin）」生态**：不仅支持图片置顶悬浮，还支持文本/色值/动图贴图、鼠标穿透（Click-Through）、贴图分组、旋转/翻转、无级缩放与透明度调节；**杀手锏体验在于贴图上的文字无需单独弹窗即可直接鼠标划词复制**。
  3. **免费且高完成度的基础闭环**：截图、贴图、基础离线 OCR、长截图、基础录屏对个人用户免费且无广告。
  4. **高阶功能商业化**：AI 翻译、表格识别转 Excel、公式识别转 LaTeX、文档识别等采用会员/Pro 订阅制。
- **macOS 端的痛点与我们的切入机会**：
  1. **跨平台质感隔阂**：跨平台架构导致部分窗体行为、菜单交互及 Retina 细节与纯正 macOS 原生工具仍有差距。
  2. **功能膨胀导致内存与体积上升**：内置长截图、录屏、GIF 编码、多类 AI 识别模块后，常驻或高频多贴图场景下的资源开销不如极简原生工具克制。

### 1.2 macOS 主流截图软件横向对比

| 评估维度 | **PixPin** | **Snipaste** | **Shottr** | **CleanShot X** | **PinGo（本产品目标）** |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **平台定位** | 跨平台（Win / macOS） | 跨平台（Win / macOS） | macOS 原生（Apple Silicon 极致优化） | macOS 独占（商业套件） | **macOS 和 Windows 原生界面** |
| **定价模式** | 基础免费 / 高级识别 Pro 订阅 | 基础免费 / Pro 付费 | 基础免费 / ~$12 Pro | ~$35 买断 + 云服务订阅 | **完全免费开源（MIT，`.dmg` 分发）** |
| **体积与内存** | 较轻量，随功能增多有所上升 | 极低内存，非常克制 | **极小体积与几乎零待机内存** | 体积较大（200MB+），内存偏重 | **包体 ≤ 15 MB，待机 ≤ 20 MB** |
| **唤起速度** | 快 | 极快 | **毫秒级秒开** | 较快 | **< 16 ms（单帧瞬开）** |
| **贴图（Pin）能力** | **极强**（穿透/分组/划词复制） | **行业标杆**（键盘流/多图悬浮） | 基础贴图（非核心重心） | 基础（Quick Access + Pin） | **顶配贴图生态 + 划词复制 + 穿透** |
| **离线 OCR** | 内置本地 OCR（部分高阶付费） | 较弱（依赖外部或基础能力） | **极速本地 OCR + 二维码 + 自动脱敏** | 高精度本地 OCR | **Apple Vision Neural Engine 免费极速 OCR** |
| **滚动长截图** | 强（自动/手动拼接） | 弱/受限 | 强（网页长图顺滑） | 极强（行业天花板） | **v1.0 内置完整支持（帧差分特征拼接）** |
| **录屏 / GIF** | 支持（MP4/GIF/WebP） | 不支持 | 不支持（专注静态图） | 极强（视频+GIF+云链） | v1.x 后续可选扩展（不拖累 v1.0 内存） |
| **macOS 原生契合** | 中上 | 中 | **极高** | **极高** | **极高（Native UI + Metal + 纯 Go 零 dylib）** |

### 1.3 差异化产品定位（甜点区）

PinGo 不做“大而全的录屏云存储套件”，而是精准切入**「Shottr 的 Apple Silicon 极致性能与低内存」×「PixPin / Snipaste 的顶配贴图工作流」×「Apple Vision 免费离线极速 OCR」**的交集，并在 **v1.0 首发即交付完整版能力**：

1. **零浏览器内核与零伴生动态库开销**：坚决弃用 Electron 与 `WKWebView`，采用 **MyGo Native UI（`package ui` + Metal GPU 绘制）**，彻底消除单 WebView 动辄 80~150 MB 的内存基线与白屏闪烁；主体与系统调用 100% 纯 Go（`CGO_ENABLED=0`）裸调 macOS Objective-C Runtime，二进制极简可控。
2. **把贴图做到极致**：继承 Snipaste 的零干扰键盘流与 PixPin 的“鼠标穿透、透明度、贴图内直接划词复制”，专为开发者、产品经理、设计师打造桌面级常驻参考工作台。
3. **榨干 Apple 硬件红利**：锁定 macOS 14.0+，直接裸调 `ScreenCaptureKit`（`SCScreenshotManager`）与 `Vision.framework`，零外置模型体积即可享受 Neural Engine 驱动的毫秒级中/英/日/韩离线 OCR 与条码识别。

---

## 2. 产品目标与硬性性能指标（SLA）

下表保留 macOS 验收基准。Windows 使用相同目标作对照，工作集、桌面读回及帧回调的统计口径和差距见 [Windows 实测记录](windows-performance.md)。

以下指标作为 v1.0 完整版工程验收红线（以 Apple Silicon M 系列 Mac、16GB 统一内存、双屏 4K Retina 环境下压测为准）：

| 性能指标 | 目标值（Target） | 工程红线（Hard Limit） | 测量口径与约束 |
| :--- | :--- | :--- | :--- |
| **常驻待机内存（无贴图）** | **15 ~ 20 MB** | **≤ 30 MB** | 启动后处于菜单栏待机态 5 分钟，macOS 活动监视器 Physical Footprint / RSS；含预编译 Metal 管线与 1×1 无纹理覆盖层窗口壳（常驻开销 < 2 MB） |
| **待机 CPU 占用** | **0.0%** | **≤ 0.1%** | 无用户操作时 100% 事件驱动休眠，严禁后台 Timer 轮询 |
| **热键交互唤起延迟** | **< 8 ms** | **< 16 ms（60Hz 单帧内）** | 热键触发 → 预热轻壳展开全屏透明交互层 + `CGWindowList` 窗口吸附就绪且可立即拉框 |
| **零拷贝冻屏锁入延迟** | **< 16 ms（常规 / 2K 屏）** | **4K / 5K 逼近 WindowServer 物理底噪（≤ 35 ms）** | 依赖预缓存 `SCContentFilter` + `captureSampleBufferWithFilter` `IOSurface` 零拷贝绑定 Metal 纹理，并与交互层严格并行，用户无等待卡顿感 |
| **单张 1080p 贴图内存增量** | **~8 ~ 12 MB** | **≤ 16 MB** | 接近未压缩 RGBA 位图/Metal 纹理理论下限；关闭贴图后立即归还内存与显存 |
| **截图退出后内存回落** | **3 秒内回落至待机基线 +2 MB 内** | **无持续泄漏** | 连续执行 50 次「截屏 → 标注 → 取消/复制」循环，内存呈锯齿状完整回落 |
| **离线 OCR 识别耗时** | **常规选区 < 150 ms** | **全屏 < 400 ms** | 基于 `VNRecognizeTextRequest`（Accurate 模式 + Neural Engine） |
| **交互渲染帧率** | **60 / 120 FPS 满帧** | **不低于显示器刷新率** | ProMotion 120Hz 下选区拖拽、放大镜跟随、矢量标注绘制无掉帧 |
| **应用 `.app` 包体积** | **8 ~ 12 MB** | **≤ 15 MB** | 纯 Go 二进制 + 极简资产；无伴生 `.dylib`、无 OCR 模型、无浏览器内核 |

---

## 3. 核心功能需求规格（v1.0 完整版范围）

以下 3.1 至 3.6 全部纳入 **PinGo v1.0 完整版首发交付**；3.7 为不阻塞 v1.0 发布的 v1.x 后续可选演进项。

### 3.1 智能截图引擎（核心主链路）

1. **多屏瞬时冻屏捕获（双阶段并行 + 活动屏优先）**：
   - 全局快捷键触发后，采用**双阶段并行 + 活动屏优先**策略：热键瞬间立即在光标所在屏幕展开 `< 16 ms` 可交互透明覆盖层与窗口边界高亮，同时并行调用 macOS 14+ `ScreenCaptureKit`（`SCScreenshotManager.captureSampleBufferWithFilter`）通过 `IOSurface` 零拷贝抓取活动屏并锁入冻屏（其余副屏并发补齐，不因多屏串行拖慢首屏响应）。
   - 支持异构 DPI（如内建 2x Retina + 外接 1x/2x 显示器），覆盖系统菜单栏、Dock 及全屏应用（Spaces），确保下拉菜单、Hover 气泡、右键菜单等瞬态 UI 稳定截取。
2. **双层智能边界自动吸附**：
   - **窗口级吸附**：基于 `CGWindowListCopyWindowInfo` 获取可见窗口层级与精确 Bounds，鼠标滑过自动高亮对应窗口边界。
   - **UI 控件级精细识别**：结合 macOS `Accessibility`（`AXUIElementCopyElementAtPosition`）识别窗口内部按钮、输入框、侧边栏、网页容器等子元素，支持鼠标滚轮在父/子元素层级间自由切换。
3. **像素级放大镜与取色器**：
   - 光标附近自动跟随展示 11×11 像素网格放大镜（遇屏幕边缘自动翻转避让），实时显示光标坐标 `(x, y)`、当前选区宽高 `(w × h px/pt)` 及当前像素色值。
   - 快捷键 `C` 复制当前色值（支持 HEX / RGB / HSL，`Shift` 切换格式）。
   - 方向键 `↑ ↓ ← →` 支持 1px 精调选区位置；`Option + 方向键` 精调选区右/下边界。
4. **选区快捷流转与增强模式**：
   - 选区四边与八个锚点支持自由拖拽调整；双击选区或按 `Return` 立即复制图像至剪贴板并退出；`Cmd+S` 弹出保存或静默保存至默认路径；`Cmd+T` / `P` 原地生成贴图；`Esc` 取消并立即销毁捕获帧。
   - **延时截图（3s / 5s）**：在菜单栏或截图模式中触发，倒计时结束后自动冻屏，用于捕获需点击激活才出现的悬浮/菜单状态。
   - **重复上次选区**：一键按上次截图的精确坐标与尺寸直接截取，适合周期性比对画面或批量固定区域采样。

### 3.2 就地矢量标注工具栏（核心主链路）

1. **智能避让浮动工具栏**：
   - 选区确定后在选区外侧下方自动展开（底部空间不足时自动切至顶部或选区内部），采用原生暗色/磨砂样式，避免遮挡目标编辑区域。
2. **完整标注工具矩阵**：
   - **基础几何**：矩形、圆角矩形、椭圆（按住 `Shift` 锁定正方形/正圆）、直线、箭头。
   - **自由与高亮**：自由画笔、半透明荧光高亮笔。
   - **文字标注**：点击即输入、支持字号与颜色切换，原生适配 macOS 中文输入法（IME 候选框精准跟随光标位置）。
   - **隐私遮挡**：像素马赛克画笔 / 矩形马赛克、高斯模糊（支持强度调节）。
   - **步骤序号**：自动递增圆圈数字标记（1, 2, 3...），适合编写操作教程与 Bug 复现指引。
3. **非破坏性矢量编辑模型**：
   - 所有标注均作为独立矢量图元保存，未导出前可随时选中拖动、缩放、调整颜色/线宽/字号，支持无限步 `Cmd+Z` 撤销与 `Cmd+Shift+Z` 重做；导出或复制时按当前 Retina 物理分辨率进行最终合图栅格化。

### 3.3 超级贴图 Pixel Pin（核心主链路 + 增强体验）

1. **原地零跳变无缝贴图**：
   - 在截图界面按下 `Cmd+T`（或点击工具栏「钉住」图标），当前选区在**完全相同的屏幕坐标与 Retina 清晰度**下直接转化为无边框置顶浮窗（`AlwaysOnTop` + 跨所有 Spaces / 全屏应用可见），零闪烁、零跳变。
2. **剪贴板一键贴图**：
   - 全局快捷键（默认 `Control + 2`）直接读取系统剪贴板并贴出：
     - 剪贴板为图像时：直接渲染为图像贴图；
     - 剪贴板为纯文本 / HEX 色值时：自动识别渲染为高可读性等宽文本便签卡片或色块参考卡片（附带 HEX/RGB 信息）。
3. **贴图高频交互能力**：
   - **拖拽与无级缩放**：左键拖拽自由移动；鼠标滚轮以光标为中心无级缩放（10% ~ 500%），角标瞬时提示当前缩放百分比。
   - **透明度调节**：`Option + 滚轮` 调节窗口透明度（10% ~ 100%），便于半透明叠图对齐 UI 设计稿或终端参考。
   - **原生鼠标穿透（Click-Through）**：直接调用 MyGo 窗口 `SetIgnoreMouseEvents(true)`，开启后鼠标点击直接穿透至下层 IDE/Figma/浏览器；支持通过菜单栏按钮或全局热键 `Control + Shift + P` 一键解除全部穿透。
   - **几何变换、折叠与隐藏**：支持顺/逆时针 90° 旋转、水平/垂直镜像翻转；双击贴图切换为紧凑「缩略图模式」，再次双击恢复原尺寸；支持全局热键 `Control + Shift + H` 一键隐藏/显示全部贴图。
4. **贴图内直接划词复制（In-Pin Live Text OCR）**：
   - 贴图激活状态下，按 `Cmd+O` 或点击悬浮工具按钮按需触发离线 Vision OCR（**绝不对每张新贴图自动预跑 OCR，保障零额外静默功耗**）。
   - 识别完成后，在贴图表面渲染透明文本选区层，用户可像在网页或 PDF 中一样直接鼠标拖选单行/多行文字并 `Cmd+C` 复制。
5. **贴图二次标注与右键菜单**：
   - 右键菜单涵盖：复制图像、另存为、贴图内划词 / 全文 OCR、开启/关闭鼠标穿透、重置缩放（100%）、旋转/翻转、阴影开关、**二次标注**（呼出轻量标注栏补充标记）、销毁关闭（立即释放全部内存与纹理）。

### 3.4 原生离线 OCR 与条码识别（核心主链路）

1. **识别引擎**：
   - 完全裸调 macOS 系统内置 `Vision.framework`：
     - `VNRecognizeTextRequest`（启用 `accurate` 识别级别与语言修正，自动支持简体中文、繁体中文、英文、日文、韩文及代码混排识别）。
     - `VNDetectBarcodesRequest`（自动识别选区内的二维码 QR Code 与常见一维条形码，支持一键复制解析出的 URL 或文本）。
2. **双触发工作流**：
   - **流程 A（静默极速 OCR）**：全局「截图 OCR」热键（默认 `Control + 3` 或 `Option + O`）→ 框选区域松手即触发 Vision 识别 → 自动写入系统剪贴板 → 屏幕右上角/底部弹出轻量原生 Toast（提示“已识别并复制 XX 字”与预览片段，1.5s 自动消失）。
   - **流程 B（截图内交互式 OCR）**：截图工具栏点击「OCR」→ 原地高亮可划词透明层或弹出轻量可编辑文本浮窗，支持自由拖选部分文字复制与排版切换。
3. **智能文本后处理**：
   - 基于 Vision 返回的各文本行 `BoundingBox` 计算行高、垂直间距与左对齐缩进，智能区分「同一段落内的自动折行」与「真实换行/空行」，提供「智能合并段落 / 保留原始换行」一键切换。

### 3.5 滚动长截图（v1.0 完整版内置）

1. **触发与区域锁定**：
   - 截图工具栏点击「滚动长截图」图标，或通过全局热键 `Control + 4` 框选需要滚动捕获的视口区域（如浏览器长页面、聊天窗口、IDE 日志区）。
2. **智能拼接引擎**：
   - 监听用户手动滚轮或按提示自动向下滚动，实时捕获连续帧；采用**滑动窗口帧差分 + 垂直图像条带特征匹配（Row/Block Hash + SAD 校验）**，剔除固定吸顶导航栏/悬浮侧边栏干扰，实现像素级无缝拼接。
3. **实时预览与内存受控**：
   - 目标选区侧边实时渲染缩略长图预览，提示当前已拼接总高度；支持滚动过快提示、中途暂停、直接点击「完成」进入常规标注/复制/保存/贴图流程。
   - **低内存约束**：拼接过程中仅保留「上一帧滑动对比缓冲」与「增量确认拼接的条带数据」，避免在内存中缓存数十张完整的全屏/全区域原始帧。

### 3.6 菜单栏常驻、低内存历史记录与偏好设置（v1.0 完整版内置）

1. **无 Dock 菜单栏常驻**：
   - 配置 `LSUIElement = true` 隐藏 Dock 图标；顶部系统菜单栏常驻极简矢量图标，提供：开始截图、剪贴板贴图、截图 OCR、滚动长截图、贴图管理（全部显示/隐藏/解除穿透/清空）、历史记录、偏好设置、权限诊断、退出。
2. **权限引导与自检**：
   - 首次启动检测「屏幕录制（Screen Recording）」与「辅助功能（Accessibility）」权限状态，提供带图文指引的一键跳转系统设置按钮；未授辅助功能时自动降级为仅窗口级识别，不崩溃阻塞。
3. **低内存历史记录**：
   - 基于本地 LRU 磁盘缓存（默认保留最近 30 条，支持上限配置）；**待机与截图时零常驻大图内存**，仅在用户打开历史面板时按需异步解码轻量缩略图，面板关闭后立即释放；支持将历史截图一键重新复制、贴图或二次标注。
4. **纯 Native UI 偏好设置面板**：
   - 全局快捷键自定义（含按键录制与 macOS 系统热键冲突检测）；
   - 默认保存路径、文件命名模板（日期/时间/应用名变量）、导出格式（PNG / JPEG 质量滑块 / WebP）及 Retina 1x/2x 导出策略；
   - 开机自启动开关（裸调 `SMAppService.mainAppService`）。

### 3.7 v1.x 后续可选演进（不阻塞 v1.0 发布）

- **隐私自动脱敏**：结合 Vision OCR 与本地正则（邮箱、手机号、身份证、常见 API Key/Token 前缀）一键模糊敏感区域。
- **极简录屏 / GIF**：利用 `SCStream` + Apple VideoToolbox 硬件编码实现低占用的区域 GIF/MP4 录制。
- **BYOK AI 翻译**：允许用户自填 API Key 对 OCR 文本进行多语言对照翻译（保持应用默认 100% 离线零网络原则）。

---

## 4. 核心交互流程与快捷键设计

### 4.1 状态机与内存释放生命周期

为守住「待机 ≤ 20 MB」、「< 16 ms 单帧瞬开」与「无内存泄漏」底线，截屏覆盖层采用**无纹理轻壳预热 + 显存帧缓冲用完即卸**的严格生命周期：

```mermaid
stateDiagram-v2
    [*] --> Idle: "应用启动 (LSUIElement + 1x1 无纹理窗口壳预热 <=20MB)"
    Idle --> Capturing: "按下截图/OCR/长截图全局热键 (T=0ms)"
    Capturing --> OverlayActive: "T<8~16ms 预热轻壳展开可交互; 并行 SampleBuffer->IOSurface->MTLTexture 零拷贝锁入冻屏"
    Capturing --> Idle: "权限缺失 -> 弹出系统权限引导"

    OverlayActive --> Annotating: "框选/吸附区域完成，展开浮动工具栏"
    Annotating --> OverlayActive: "重新调整选区"
    Annotating --> Idle: "Esc 取消截图并丢弃未保存的标注"
    Annotating --> ScrollingCapture: "点击长截图 / Control+4 进入滚动拼接"

    ScrollingCapture --> Annotating: "结束滚动 -> 释放滑动帧缓冲，保留合图进入标注"
    ScrollingCapture --> Idle: "Esc 取消 -> 销毁滚动缓冲并卸载覆盖层纹理"

    Annotating --> ActionCopy: "双击 / Return (合图写入剪贴板)"
    Annotating --> ActionSave: "Cmd+S (编码 PNG/JPEG/WebP 落盘)"
    Annotating --> ActionOCR: "点击 OCR / 热键 (Vision 本地识别)"
    Annotating --> PinCreated: "Cmd+T / P (原坐标创建置顶贴图窗口)"

    OverlayActive --> Idle: "Esc 取消 -> 释放 CMSampleBuffer/IOSurface, 解绑纹理并缩回 1x1 orderOut"
    ActionCopy --> Idle: "写入剪贴板 -> 释放帧缓冲/解绑纹理并缩回 1x1 orderOut"
    ActionSave --> Idle: "保存文件 -> 释放帧缓冲/解绑纹理并缩回 1x1 orderOut"
    ActionOCR --> Idle: "复制结果+Toast提示 -> 释放帧缓冲/解绑纹理并缩回 1x1 orderOut"
    ActionOCR --> Idle: "Esc 取消截图并忽略后续识别结果"
    PinCreated --> Idle: "贴图独立常驻 -> 释放全屏帧缓冲并缩回 1x1 orderOut"

    Idle --> PinCreated: "Control+2 读取剪贴板图像/文本直接生成贴图"
    PinCreated --> Idle: "关闭贴图 -> 销毁贴图窗口并释放对应位图与显存"
```

### 4.2 默认快捷键体系

兼顾 macOS 原生习惯与 PixPin / Snipaste 老用户肌肉记忆（所有全局热键均可在偏好设置中自定义）：

| 作用域 | 动作 | 默认快捷键 | 说明 |
| :--- | :--- | :--- | :--- |
| **全局热键** | 唤起智能截图 | `Control + 1`（备用 `Cmd + Shift + X`） | 与 PixPin 默认键位对齐，避开系统 `Cmd+Shift+4` |
| **全局热键** | 剪贴板一键贴图 | `Control + 2` | 将剪贴板图像/文本/色值直接钉在屏幕上 |
| **全局热键** | 极速截图 OCR | `Control + 3`（或 `Option + O`） | 框选松手即识别并写入剪贴板 |
| **全局热键** | 唤起滚动长截图 | `Control + 4` | 框选滚动区域并进入实时拼接模式 |
| **全局热键** | 显示 / 隐藏全部贴图 | `Control + Shift + H` | 一键清屏或恢复工作区所有贴图 |
| **全局热键** | 解除所有贴图鼠标穿透 | `Control + Shift + P` | 防止贴图开启穿透后无法直接右键操作 |
| **截图界面** | 确认并复制图像 | `Return` / `双击选区` | 自动合图写入剪贴板并释放覆盖层 |
| **截图界面** | 原地生成贴图 | `Cmd + T` 或 `P` | 原坐标无缝转为置顶浮窗 |
| **截图界面** | 触发选区 OCR | `Cmd + O` | 提取选区文字或条码 |
| **截图界面** | 复制当前像素色值 | `C`（`Shift` 切换 HEX/RGB/HSL） | 仅在光标未进入文本输入框时生效 |
| **截图界面** | 1px 精调位置 / 尺寸 | `↑ ↓ ← →` / `Option + 方向键` | 像素级精细微调选区 |
| **截图界面** | 撤销 / 重做标注 | `Cmd + Z` / `Cmd + Shift + Z` | 支持无限步矢量操作历史 |
| **截图界面** | 退出截图 | `Esc` | 立即取消并释放截屏纹理 |
| **贴图窗口** | 缩放贴图 / 调节透明度 | `滚轮` / `Option + 滚轮` | 无级缩放（10%~500%）/ 透明度（10%~100%） |
| **贴图窗口** | 缩略图折叠 / 还原 | `双击贴图` | 折叠为迷你图标或还原尺寸 |
| **贴图窗口** | 贴图内文字识别/划词 | `Cmd + O` 或工具按钮 | 在贴图表面按需启用原生划词选区 |
| **贴图窗口** | 关闭当前贴图 | `Esc` / `Cmd + W` | 立即销毁窗口与对应显存/堆内存 |

---

## 5. MyGo + macOS 原生技术架构与极低内存设计

### 5.1 为什么选择 MyGo Native UI（`package ui`）而非 WKWebView

MyGo 同时提供 `WKWebView` 前端模式与纯 Go Native UI 模式（`github.com/egoist/mygo/ui`）。针对 PinGo 这一高实时性、高内存敏感型工具，**全栈采用 MyGo Native UI 是达成性能指标的决定性选择**：

| 对比维度 | WKWebView 模式（不采用） | MyGo Native UI 模式（`package ui` + Metal，采用） |
| :--- | :--- | :--- |
| **待机/冷启动内存** | 每个 WebView 实例引入独立渲染进程，通常占用 **80 ~ 150 MB+** | 零浏览器引擎，**整进程待机可控制在 15 ~ 25 MB** |
| **覆盖层首帧延迟** | 需初始化 HTML/JS 上下文与 Canvas 传输序列化，易产生百毫秒白屏 | **交互 < 8 ms（红线 < 16 ms），`IOSurface` 零拷贝绑定纹理 < 0.1 ms** |
| **大图纹理传输** | 全屏 5K Retina 位图需 Base64/Blob/IPC 拷贝，内存翻倍且卡顿 | **原始像素缓冲直接上传 GPU 纹理**，零拷贝或极少拷贝 |
| **多贴图扩展性** | 每多一个贴图若多开一个 WebView，内存呈线性暴涨 | 多个轻量化 Metal 窗口共享应用核心与基础着色器，开销极低 |

### 5.2 MyGo 已内置能力 vs `purego/objc` 裸调边界核查

经核查 `github.com/egoist/mygo` 与 `github.com/ebitengine/purego/objc` 的现有能力，明确以下**零重复造轮子、零伴生 `.dylib`** 的精确边界：

#### A. 直接复用 MyGo 核心已内置能力
- **窗口与浮窗控制**：`WindowOptions`（`Frameless`、`Transparent`）、`SetAlwaysOnTop`、`SetOpacity`、`SetHasShadow`、`SetVisibleOnAllWorkspaces`（跨桌面 Spaces 可见）、**`SetIgnoreMouseEvents(true)`（原生鼠标穿透）**、**`SetContentProtection(true)`（防截屏包含自身 UI，对长截图与避让自身窗口极有用）**，以及底层 `NSPanel` / `NSWindowStyleMaskNonactivatingPanel` 支持。
- **系统集成与渲染**：`LSUIElement` 无 Dock 配置、`Tray` 菜单栏托盘与上下文菜单、全局快捷键、`mygo.Clipboard`（`ReadImage` / `WriteImage` / `ReadText` / `WriteText`）、`mygo.Screen`（显示器工作区与 DPI）、`github.com/egoist/mygo/ui`（Metal GPU 原生绘制 `ui.Canvas` / `ui.Painter`）。

#### B. MyGo 未封装部分 → `internal/macos` 100% 纯 Go 裸调（`purego` + `purego/objc`）
严格遵循 `CGO_ENABLED=0` 与**零伴生 `.dylib`** 原则，通过 `purego.Dlopen` 动态加载系统框架并调用 `objc.Send` / `objc.NewBlock` / `purego.RegisterLibFunc`：

1. **`ScreenCaptureKit.framework`（锁定 macOS 14.0+，亚帧零拷贝链路）**：
   - **放弃 `captureImageWithFilter`（返回 `CGImage` 易触发 CPU 拷贝与通道转换）**，改用 **`SCScreenshotManager.captureSampleBufferWithFilter:configuration:completionHandler:`** 直接获取 `CMSampleBuffer`。
   - **零拷贝直通 Metal 纹理**：经 `CMSampleBufferGetImageBuffer` → `CVPixelBufferGetIOSurface` 提取底层 `IOSurface`，通过 `MTLDevice.newTextureWithDescriptor:iosurface:plane:`（原生 `kCVPixelFormatType_32BGRA` / `.bgra8Unorm` + `.storageModeShared` Apple Silicon 统一内存直映射）绑定为 `MTLTexture`，绑定耗时 **< 0.1 ms**，零 CPU 拷贝、零额外显存翻倍。
   - **`SCShareableContent` 与 `SCContentFilter` 预缓存**：监听 `CGDisplayRegisterReconfigurationCallback` 与 `NSApplicationDidChangeScreenParametersNotification` 在后台异步维护显示器及 `SCContentFilter` 缓存，彻底消除热键路径上 20~60 ms 的 WindowServer 枚举 IPC 延迟（降至 **0 ms**）。
   - 使用 `objc.NewBlock`（配合 `.Copy()` 与回调结束后显式 `.Release()`）和 `objc.Send` 完成调用；由于锁定 macOS 14+，无需维护旧版 macOS 12/13 的 `SCStream` 降级逻辑。
2. **`Vision.framework`**：
   - 通过 `objc.Send` 同步调用 `VNImageRequestHandler` + `VNRecognizeTextRequest` + `VNDetectBarcodesRequest`，每次调用严格成对执行 `objc_autoreleasePoolPush` / `objc_autoreleasePoolPop`，确保无临时 Objective-C 对象滞留。
3. **`CoreGraphics` & `ApplicationServices`**：
   - 通过 `purego.RegisterLibFunc` 直接绑定 C 函数：`CGWindowListCopyWindowInfo`（窗口边界）、`CGPreflightScreenCaptureAccess` / `CGRequestScreenCaptureAccess`（录屏权限检测）、`CGImage` 底层 `CGDataProviderCopyData` 原始像素提取、`AXIsProcessTrusted` 与 `AXUIElementCopyElementAtPosition`（UI 控件级吸附）。
4. **`AppKit` 覆盖层级补强（按需）**：
   - 若验证发现 MyGo `SetAlwaysOnTop` 默认 `NSFloatingWindowLevel` 无法覆盖 macOS 顶部菜单栏或全屏 Space，则通过 `objc.Send` 直接对截屏覆盖层 `NSWindow` 设置 `NSScreenSaverWindowLevel`（或 `CGShieldingWindowLevel`）与 `NSWindowCollectionBehaviorFullScreenAuxiliary`。
5. **`ServiceManagement.framework`**：
   - 通过 `objc.Send` 调用 `SMAppService.mainAppService` 实现原生开机自启动注册与状态查询。

### 5.3 分层系统架构

```mermaid
flowchart TD
    subgraph UILayer["UI 与交互层 (MyGo package ui / Metal GPU 渲染)"]
        Overlay["截屏覆盖层 (ui.Canvas: 冻屏纹理 + 选区遮罩 + 放大镜 + 矢量标注)"]
        Toolbar["浮动标注工具栏 (智能避让 + 属性面板)"]
        PinWin["贴图浮窗 (无边框透明 + 缩放/旋转/穿透 + 划词透明层)"]
        TrayAndPref["菜单栏 Tray 菜单 + 历史面板 + 原生偏好设置页"]
    end

    subgraph CoreLayer["应用核心层 (100% Pure Go, CGO_ENABLED=0)"]
        StateMachine["核心状态机与事件总线"]
        CoordEngine["多屏逻辑坐标 <-> Retina 物理像素变换引擎"]
        VectorEngine["非破坏性矢量标注与栅格化合图引擎"]
        StitchEngine["滚动长截图帧差分与条带特征拼接引擎"]
        OCRPost["OCR BoundingBox 段落智能合并器"]
        MemPool["内存池 (sync.Pool) 与 LRU 磁盘历史管理器"]
    end

    subgraph PlatformLayer["macOS 14+ 平台适配层 (零伴生 dylib)"]
        MyGoBuiltins["MyGo 内置能力 (LSUIElement / Tray / Hotkey / SetIgnoreMouseEvents / SetVisibleOnAllWorkspaces / Clipboard)"]
        MacBridge["纯 Go 裸调桥接 (internal/macos via purego & purego/objc)"]
        SCK["ScreenCaptureKit (预缓存 SCContentFilter + SampleBuffer -> IOSurface 零拷贝)"]
        Vision["Vision.framework (VNRecognizeTextRequest / VNDetectBarcodesRequest)"]
        CGAndAX["CoreGraphics / AXUIElement / AppKit Level / SMAppService"]
    end

    UILayer --> CoreLayer
    CoreLayer --> MyGoBuiltins
    CoreLayer --> MacBridge
    MacBridge --> SCK
    MacBridge --> Vision
    MacBridge --> CGAndAX
```

### 5.4 极低内存与 < 16 ms 极速响应的五大工程守则

1. **无纹理窗口壳预热 + 用完即卸显存（替代全量冷创建）**：
   - 若每次按下热键才从零创建 `NSWindow` + `CAMetalLayer` + 编译 Metal Shader，冷创建本身就会耗去 20~40 ms，无法突破 `< 16 ms`。
   - 改为应用启动时预编译 Metal 渲染管线并保留一个 **1×1 隐藏、无绑定纹理、无全屏 Backbuffer 的极简覆盖层窗口壳（常驻开销 < 1~2 MB）**；热键触发时仅执行 `setFrame` + `orderFrontRegardless`（**< 2 ms**）；截图结束或按 `Esc` 时立刻解绑 `MTLTexture`、释放 `CMSampleBuffer` / `IOSurface`，并将窗口缩回 1×1 `orderOut` 销毁全屏 Drawable，同时按需触发 `runtime/debug.FreeOSMemory()` 归还物理页，兼得 `< 16 ms` 瞬开与 `≤ 20 MB` 待机内存。
2. **双阶段亚帧并行 + `IOSurface` 零拷贝直通 Metal + 活动屏优先**：
   - **Stage 1（T < 8 ms）**：热键触发瞬间展开预热窗口透明交互层并同步拉取 `CGWindowListCopyWindowInfo`（~1~2 ms），准星、放大镜框与窗口吸附边框立即响应鼠标操作；
   - **Stage 2（T = 0 ms 并行发起）**：利用预缓存 `SCContentFilter` 优先抓取光标所在屏幕的 `CMSampleBuffer`，`IOSurface` 零拷贝映射为 `.bgra8Unorm` Metal 纹理并平滑锁入冻屏（副屏并发补齐），全程严禁 `CGImage` / PNG 中转；仅当用户执行「复制图像（`mygo.Clipboard.WriteImage`）」或「`Cmd+S` 保存落盘」时，才按需编码为 PNG/JPEG/WebP。
3. **裸调 ObjC Runtime 零泄漏规范（Block 与 AutoreleasePool）**：
   - 所有通过 `objc.NewBlock` 创建的异步回调（如 `ScreenCaptureKit` 完成块），必须在回调触发并将结果拷贝回 Go 通道后立即调用 `.Release()`；
   - 所有跨 Go/ObjC 边界的同步批处理（特别是 `Vision` OCR、高频 `CGWindow`/`AXUIElement` 轮询）必须包裹 `objc_autoreleasePoolPush` / `objc_autoreleasePoolPop`，严防 Objective-C 自动释放池堆积。
4. **贴图与长截图内存精细管控**：
   - 贴图窗口只拷贝并持有选区裁剪后的最小像素切片（断开与全屏原始缓冲的 Slice 底层数组引用）；关闭贴图即销毁位图与显存。
   - 滚动长截图仅维护「最近一帧滚动窗口缓冲」与「增量确认拼接条带」，严禁在内存中堆积完整历史帧序列。
5. **按需脏区重绘（Zero Idle GPU/CPU）**：
   - 覆盖层开启后，若光标静止且无动画状态，不空转 120Hz 刷新循环；仅在指针移动、滚轮缩放或标注变化时触发重绘，保障 MacBook 续航。

### 5.5 Phase 0 / M0 关键技术验证清单

> 工具链按 go.mod 锁定。Windows 实机验证与 macOS 交叉编译分开记录，macOS 实机验收待补。

进入正式业务编码前，先用 3~5 天完成 M0 技术验证 PoC，逐一消除以下风险：

1. **`purego/objc` 裸调 macOS 14 `SCScreenshotManager(SampleBuffer)` + 纳秒级耗时打点**：使用 `objc.NewBlock` 验证 `captureSampleBufferWithFilter` → `IOSurface` → `MTLTexture` 零拷贝管线，在 M0 阶段植入精确分段计时（热键触发 → 1×1 窗口壳 `orderFront` → `CGWindowList` → `SampleBuffer` 回调返回 → `IOSurface` 绑帧 → 首帧 Metal Present），实测验证交互就绪 **< 16 ms（目标 < 8 ms）**，并摸清不同分辨率（2K/4K/5K）下的 WindowServer 物理耗时上限。
2. **`purego/objc` 同步调用 `Vision.framework`**：实测 `VNRecognizeTextRequest` 与 `VNDetectBarcodesRequest` 在中英混排截图下的耗时（目标 < 150 ms）及连续调用 100 次的内存零增长表现。
3. **MyGo 窗口全屏覆盖与穿透联动**：实测 MyGo `SetIgnoreMouseEvents`、`SetVisibleOnAllWorkspaces`、`SetContentProtection`，并验证截屏覆盖层能否稳定覆盖 macOS 菜单栏、Dock 与独立全屏 Space（必要时通过 `objc.Send` 提升 `NSWindow.level`）。
4. **MyGo `package ui` 中文 IME 与异构多屏**：实测文字标注下 macOS 中文输入法候选框跟随与上屏行为，以及内建 Retina（2x）+ 外接 1x/2x 显示器并排时的坐标对齐精度。

---

## 6. 面向 v1.0 完整版的研发里程碑

| 阶段 | 周期估算 | 核心交付目标与验收标准 |
| :--- | :--- | :--- |
| **M0：环境配置与核心 PoC** | 3 ~ 5 天 | 1. 安装配置 `go`（`arm64`）与 `mygo` 环境，初始化开源项目骨架。<br>2. 跑通预缓存 `SCContentFilter` + `purego/objc` 裸调 `SCScreenshotManager(SampleBuffer)` → `IOSurface` 零拷贝绑定 Metal 纹理 → `Esc` 解绑显存并缩回 1×1 `orderOut` 闭环。<br>3. 跑通 `purego/objc` 裸调 `Vision` OCR、窗口穿透与全屏 Space 覆盖。<br>4. 纳秒级打点实测：待机内存 ≤ 20 MB、交互唤起 **< 16 ms（目标 < 8 ms）**、`IOSurface` 零拷贝绑帧耗时 < 0.1 ms、连续 OCR 无内存泄漏。 |
| **M1：截图、标注与贴图主链路** | 2 周 | 1. 多屏异构 Retina 冻屏、窗口级（`CGWindow`）+ 控件级（`AXUIElement`）双层吸附、放大镜取色、1px 精调、延时截图、重复上次选区。<br>2. 浮动工具栏与全部非破坏性矢量标注（几何/画笔/荧光笔/中文 IME 文字/马赛克模糊/步骤序号/无限撤销重做）。<br>3. 超级贴图基础闭环（原地零跳变贴图、剪贴板图片/文本/色值贴图、缩放、透明度、`SetIgnoreMouseEvents` 穿透、旋转翻转、折叠、全局显示/隐藏）。 |
| **M2：OCR 闭环、长截图与完整交互** | 2 周 | 1. 离线 OCR 双触发（静默极速 OCR + 截图内交互式识别 + 智能段落合并）与二维码/条码识别。<br>2. **贴图内直接划词复制（In-Pin Live Text OCR）**与贴图二次标注。<br>3. **滚动长截图**（帧差分 + 垂直特征无缝拼接、实时侧边缩略预览）。<br>4. 菜单栏托盘、权限自检引导、低内存 LRU 历史记录面板与纯 Native UI 偏好设置页（热键自定义/导出规则/`SMAppService` 开机自启）。 |
| **M3：极限压测、开源完善与 `.dmg` 发布** | 1 周 | 1. 全量 SLA 红线压测（50 次连续截屏/长截图/OCR 内存锯齿回落测试、120Hz ProMotion 帧率测试、多屏边界回归）。<br>2. 完善开源仓库文档（中/英文 `README.md`、`LICENSE`、贡献指南、架构说明）。<br>3. 自动化构建脚本（`scripts/build-dmg.sh`）产出 `PinGo-v1.0-arm64.dmg`（及 Universal 可选）并在干净 macOS 14+ 环境完成真机安装验收。 |

---

## 7. 已锁定决策记录与开源 `.dmg` 发布规格

### 7.1 已锁定核心决策（Decisions Log）

| 决策项 | 最终结论 | 工程影响与约束 |
| :--- | :--- | :--- |
| **1. 最低系统版本** | **锁定 macOS 14.0（Sonoma）及以上** | 直接使用 `SCScreenshotManager` 现代单帧捕获 API，不维护 macOS 12/13 的 `SCStream` 降级兼容路径，保持代码极致精简。 |
| **2. 原生框架桥接策略** | **100% 纯 Go 裸调 ObjC Runtime（`purego/objc`），零伴生 `.dylib`** | MyGo 已封装的窗口穿透、跨 Space、剪贴板、托盘、热键直接复用；未封装的 `ScreenCaptureKit`、`Vision`、`CoreGraphics`、`AXUIElement`、`SMAppService` 全部通过 `purego` 裸调，严格管理 `Block.Release()` 与 `AutoreleasePool`。 |
| **3. 首版交付范围** | **v1.0 直接交付完整版** | 首版即包含智能截图（含控件识别）、全套矢量标注、超级贴图（含贴图内划词复制）、离线 OCR 与二维码、滚动长截图、LRU 历史记录与原生偏好设置页。 |
| **4. 命名、开源与分发** | **正式命名 PinGo，开源并采用 `.dmg` 发布** | 非 App Store 独立分发（避免沙盒限制全局热键与辅助功能），采用 MIT 协议开源，提供标准化 `.dmg` 打包流水线与 GitHub Releases 发布物。 |
| **5. 截图唤起速度目标** | **< 16 ms（单帧瞬开）** | 采用「`SCContentFilter` 预缓存 + `captureSampleBufferWithFilter` `IOSurface` 零拷贝直通 Metal + 1×1 无纹理窗口壳预热 + 双阶段并行与活动屏优先」架构，兼顾 `< 16 ms` 响应与 `≤ 20 MB` 待机内存。 |

### 7.2 开源工程结构与 `.dmg` 发布规范

#### 1. 推荐项目目录结构
```text
pingo/
├── cmd/pingo/              # 应用入口、菜单栏托盘初始化、全局热键注册与生命周期管理
├── internal/
│   ├── app/                # 状态机、配置持久化、权限自检、LRU 磁盘历史管理器
│   ├── capture/            # 多屏捕获调度、窗口/AXUIElement 吸附、坐标转换
│   ├── stitch/             # 滚动长截图帧差分与条带特征拼接引擎
│   ├── ocr/                # Vision 文字/条码识别封装与 BoundingBox 智能段落合并
│   ├── annotate/           # 非破坏性矢量标注图元模型、撤销重做栈与光栅化合图
│   ├── ui/                 # MyGo package ui 原生界面（覆盖层、工具栏、贴图窗、历史与设置页）
│   └── macos/              # purego / purego/objc 裸调层（ScreenCaptureKit / Vision / CG / AX / AppKit / SM）
├── assets/                 # 极简矢量图标、菜单栏 Template Icon、AppIcon.icns
├── scripts/
│   └── build-dmg.sh        # CGO_ENABLED=0 编译 -> .app 组装 -> 签名/公证 -> 压缩 .dmg 打包
├── mygo.json               # MyGo 应用配置（LSUIElement=true、BundleID、版本等）
├── go.mod
├── LICENSE
└── README.md
```

#### 2. `PinGo.app/Contents/Info.plist` 核心声明
- `LSMinimumSystemVersion`: `14.0`
- `LSUIElement`: `true`（隐藏 Dock 图标，仅菜单栏常驻）
- `NSHighResolutionCapable`: `true`
- `NSAccessibilityUsageDescription`: 说明用于精准识别窗口内部 UI 控件边界以辅助截图吸附。

#### 3. `.dmg` 打包与签名分发流程
1. **零 CGO 编译**：执行 `CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -ldflags="-s -w"`（或通过 `mygo build`），裁剪符号表以将单二进制控制在数 MB 级别。
2. **组装 `.app` Bundle**：写入可执行文件、`Info.plist`、`AppIcon.icns` 及精简资产，确认 `.app` 内**无任何第三方 `.dylib` 与浏览器运行时**。
3. **代码签名与公证策略**：
   - **正式发布（持 Apple Developer ID 证书）**：执行 `codesign --deep --force --options runtime` 开启 Hardened Runtime 并提交 `xcrun notarytool` 公证及 `stapler` 装订，确保用户下载 `.dmg` 双击即用无拦截。
   - **开源本地构建 / 无付费证书阶段**：执行 Ad-hoc 签名（`codesign -s - --deep --force PinGo.app`），并在开源 `README.md` 附带首次运行权限说明（如移除隔离属性或右键打开指引）。
4. **制作 `.dmg` 磁盘镜像**：创建包含 `PinGo.app` 与 `/Applications` 软链接的临时目录，使用 `hdiutil create -volname "PinGo" -ov -format UDZO PinGo-v1.0-arm64.dmg` 生成高压缩只读 `.dmg` 发布包。

## 8. Windows 适配决策（2026-12-13）

- Windows 从托盘访问所有操作，默认 Alt+1 至 Alt+4 分别对应截图、贴图、OCR、长截图，Alt+Shift+H/P 隐藏或显示贴图、解除全部穿透。应用内主修饰键为 Ctrl。macOS 保持原菜单与键位。
- 显示器布局与 MyGo 的 DIP 换算一致。活动屏幕优先使用 DXGI 读取，失败回退 GDI。仅在确认覆盖层已排除于捕获时并行展开，退出后释放帧和空闲窗口表面。
- 窗口按 Win32 层级排序。UI Automation 在独立线程上查询，限制深度、节点数和等待时间，超时保留窗口吸附。系统 OCR 优先简体中文、繁体中文、英文，设置页展示已安装语言。条码用 gozxing 本地解析。
- 配置保存在系统用户配置目录。开机启动使用当前用户 Run 项并尊重任务管理器禁用状态。更新器优先本机架构，macOS 保留 arm64 / amd64 文件名并兼容通用 DMG，Windows 优先安装程序。
- 本轮交付未签名 Windows x64 安装程序和便携版。暂不覆盖 Linux、Windows arm64 实机、签名与 CI。macOS 性能及权限路径由 Mac 实机另验。
