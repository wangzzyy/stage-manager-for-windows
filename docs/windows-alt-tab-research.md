# Windows Alt+Tab 与 DWM 窗口预览研究

> 状态：第二轮资料研究（2026-12-02）。这是公开 API 文档层面的结论；目标 Windows 10/11 build 上的源窗口状态矩阵仍待实测。
>
> 约束：不使用 Windows Graphics Capture（WGC）；不通过移动窗口位置来刷新预览。

## 结论先行

1. **DWM 的动态 thumbnail 关系确实是系统窗口预览技术的一部分。** Microsoft 的 DWM Thumbnail Overview 将任务栏 hover 与 Windows Vista Flip（Alt+Tab）列为示例，并将 thumbnail 描述为源窗口到目标窗口的动态持续连接。但该页面的 Alt+Tab 插图明确是 Vista Flip；它不能单独证明 Windows 10/11 当前 Shell 的全部内部实现。
2. **DwmRegisterThumbnail / DwmUpdateThumbnailProperties 负责建立和配置显示关系，不负责让源窗口重新绘制。** 注册关系成功不等于源窗口此刻有新帧可供 DWM 合成。
3. **最小化窗口是另一条路径。** 对设置了 DWMWA_HAS_ICONIC_BITMAP 的窗口，DWM 可通过 WM_DWMSENDICONICTHUMBNAIL 请求静态缩略图，应用再用 DwmSetIconicThumbnail 提供位图；Alt+Tab 聚焦时的放大预览也可能通过 WM_DWMSENDICONICLIVEPREVIEWBITMAP / DwmSetIconicLivePreviewBitmap 提供静态预览。这不是持续视频流。
4. **目前没有查到公开 Win32 API 能命令 Windows Shell 的 Alt+Tab 为另一个进程的任意窗口持续生成帧。** Shell 自己的任务切换器实现细节不是公开 API 契约；公开给应用的 DWM thumbnail API 才是可依赖的接口。
5. **屏幕外源窗口是否继续更新 DWM thumbnail，公开文档没有给出明确保证或禁止。** DwmRegisterThumbnail 的文档要求 source 是顶层窗口，但没有列出必须可见、必须在虚拟屏幕内的条件。因此“停放到屏幕外必然停止 DWM 更新”目前只能是待验证假设，不能当作已证实根因。重复调用 DwmUpdateThumbnailProperties 仍不会命令源应用绘制新帧。

## 公开机制拆解

### A. 动态 DWM thumbnail（普通窗口）

典型流程：

1. 目标进程创建一个顶层 destination window。
2. 调用 DwmRegisterThumbnail(destination, source, &thumbnail)，建立源窗口到目标窗口的缩略图关系。
3. 调用 DwmUpdateThumbnailProperties 设置可见性、源区域、目标区域、不透明度等。
4. DWM 将源窗口的合成内容动态呈现在目标窗口中；几何/可见属性变化时才需要再次更新 properties。
5. 结束时调用 DwmUnregisterThumbnail。

关键边界：
- DwmRegisterThumbnail 只建立关系，不会立即修改桌面合成。
- DwmUpdateThumbnailProperties 更新的是缩略图显示属性，不是源窗口的绘制请求。
- DWM 文档把这种关系描述为动态持续连接；但没有说明 source HWND 在屏幕外、不可见、最小化或被 cloak 时，关系是否保持更新，也没有给出这些状态下的帧率/保活承诺。

### B. Iconic thumbnail（最小化/图标化表示）

如果窗口声明 DWMWA_HAS_ICONIC_BITMAP，且 DWM 正在显示它的 iconic representation，DWM 可发送 WM_DWMSENDICONICTHUMBNAIL。窗口响应消息生成一个受尺寸限制的静态 bitmap，再调用 DwmSetIconicThumbnail。

这条机制的限制：
- 它是由 DWM 按需请求的静态图，不是持续帧流。
- 文档描述的触发条件是 DWM 正在显示 iconic representation；不能把它当成普通未最小化窗口的后台刷新 API。
- DwmInvalidateIconicBitmaps 可使缓存的 iconic 位图失效，但仍然只是触发重新请求静态位图，不会自动捕获窗口画面。

### C. Live Preview / Peek（Alt+Tab 聚焦项或任务栏预览）

WM_DWMSENDICONICLIVEPREVIEWBITMAP 与 DwmSetIconicLivePreviewBitmap 用于提供窗口或 tab 的全尺寸预览。Microsoft 文档明确说明，Alt+Tab 窗口获得焦点时也可能显示此预览。

注意命名中的 Live 容易误解：此 API 设置的是 bitmap；文档明确允许它是 snapshot 或 iconic representation，并非连续视频流。DWM 只在预览正在被查看时使用该 bitmap；若应用在未预览时调用，函数仍可能返回成功，但 bitmap 会被丢弃。并且 DWM 只在已请求 live preview、窗口设置 DWMWA_HAS_ICONIC_BITMAP、且 iconic representation 是该窗口唯一表示时，才发送该消息。

## 与 Stage Manager 当前实现对照

| 场景 | 当前项目行为 | 对预览的影响 |
|---|---|---|
| 当前舞台窗口 | 窗口留在桌面可见区域 | DWM 有机会持续获得正常合成帧 |
| 非当前舞台窗口 | parking.Service.Park 把窗口移到桌面外；停车 flags 含 SWP_NOREDRAW | 对 DWM source surface 是否继续更新未知；这是本轮要实测的核心，不可仅凭 flags 推断 |
| 侧边栏卡片 | 使用离开舞台时拍摄的 PrintWindow 静帧 | 设计上不是实时预览 |
| 舞台窗口列表 / Overview | 对源 HWND 注册 DWM thumbnail | 目标端正确注册并更新属性，仍依赖源窗口内容本身继续更新 |
| 最小化窗口 | 项目通常将其排除出舞台管理 | 不能简单借用 iconic thumbnail 机制替代普通 parked-window 的实时内容 |

相关代码入口：
- stage_mgr_go/internal/parking/parking.go：Park 与 SWP_NOREDRAW。
- stage_mgr_go/internal/app/lineup.go：舞台窗口列表的 DWM thumbnails。
- stage_mgr_go/internal/app/overview.go：所有窗口概览的 DWM thumbnails。
- stage_mgr_go/internal/winapi/thumbnail.go：DWM thumbnail API 封装。
- stage_mgr_go/internal/winapi/capture.go：现有 PrintWindow(PW_RENDERFULLCONTENT) 静帧捕获。

## 对 Alt+Tab 的正确解读

Alt+Tab 是一个由 Windows Shell 拥有的系统 UI。它可以使用 DWM 提供的窗口缩略图关系和 iconic preview 能力，但 Shell 对窗口枚举、预览缓存、虚拟桌面、cloaking、动画与激活的内部策略并没有完整公开为可复用 API。

因此不应从“Alt+Tab 看起来可以显示后台窗口”直接推导出“第三方应用可以让任意被移出桌面的 HWND 永远实时更新”。Alt+Tab 通常切换的是仍由系统正常管理的顶层窗口；Stage Manager 的 parked window 则处于不同的窗口位置/绘制生命周期状态。

## 第二轮关键澄清：SWP_NOREDRAW 不等于关闭源窗口渲染

仓库的 parking flags 包含 SWP_NOREDRAW。Microsoft 对 SWP_NOREDRAW 的定义是：在此次 SetWindowPos 操作中不重绘窗口客户区、非客户区以及因移动而露出的父窗口区域，调用方需自行使需要重绘的区域失效/重绘。

这**不能直接等价为**“从此禁止应用继续绘制”或“DWM 停止接收该窗口的新 surface”。应用之后仍可能因自身动画、定时器、显式 InvalidateRect/RedrawWindow、DirectComposition/DirectX present 等原因提交内容。反过来，某些应用可能因不再可见/不再收到有效绘制机会而停帧。结果取决于窗口状态、渲染技术和系统策略。

因此需要修正第一轮的因果链：
- 已知事实：Stage Manager 把非当前窗口移到屏幕外，并在位置变更时使用 SWP_NOREDRAW。
- 未知事实：该状态是否让特定应用停止提交 DWM 可见内容；DWM thumbnail 是否因此冻结。
- 不能声称：SWP_NOREDRAW 本身关闭了窗口后续绘制。

Microsoft 的 SWP_NOREDRAW 说明见 [WINDOWPOS / SWP_NOREDRAW](https://learn.microsoft.com/en-us/windows/win32/api/winuser/ns-winuser-windowpos)。

## DWM thumbnail 对 source HWND 的公开约束

DwmRegisterThumbnail 文档明确要求 destination 与 source 都是顶层窗口；destination 必须是桌面窗口或调用进程拥有的窗口。文档没有列出 source 必须属于调用进程，也没有列出 source 必须当前可见、非最小化或位于虚拟屏幕范围内。

这表示：
- Stage Manager 把第三方顶层 HWND 作为 source 是 API 设计允许的用法。
- API 成功注册并不代表 source 在当前状态下持续提交新帧。
- 对屏幕外、隐藏、最小化、cloaked source 的行为，必须区分“注册能否成功”“缩略图是否可见”“内容是否持续变化”三个独立结果。

## 预览路径的进一步区分

| 用户看到的 UI | 公开机制 / 说明 | 是否实时流 |
|---|---|---|
| 普通 DWM thumbnail | DwmRegisterThumbnail + DwmUpdateThumbnailProperties；动态 source-to-destination 关系 | 动态关系；帧更新仍依赖 source 内容 |
| 任务栏缩略图 / Vista Flip 预览 | DWM Thumbnail Overview 将其列为 DWM thumbnails 的场景 | 文档描述为动态连接 |
| Alt+Tab 选中窗口的大图 Peek | WM_DWMSENDICONICLIVEPREVIEWBITMAP + DwmSetIconicLivePreviewBitmap | 否；静态 bitmap，可以是 snapshot |
| Iconic thumbnail | WM_DWMSENDICONICTHUMBNAIL + DwmSetIconicThumbnail | 否；按需静态 bitmap |

注：微软的 DWM Thumbnail Overview 对 Alt+Tab 的示例标注为 Windows Vista Flip。不要将该历史示例扩大解释成现代 Windows 11 Alt+Tab 所有视觉层的实现说明。

## 下一轮需要做的验证（不先改产品行为）

建议在独立实验程序中，对同一个测试窗口建立 DWM thumbnail，并记录每种状态下缩略图是否继续变化：

1. 窗口正常显示、被另一个窗口遮挡。
2. 窗口移出虚拟屏幕边界（只在独立实验程序中测试，不改变 Stage Manager 行为）。
3. 窗口隐藏（ShowWindow(SW_HIDE)），与移出屏幕区分。
4. 窗口最小化（ShowWindow(SW_MINIMIZE)）。
5. 窗口通过 DWMWA_CLOAK cloak（若可控）。
6. 窗口位于另一个 Windows 虚拟桌面。
7. 窗口恢复正常显示。

测试窗口每 100ms 更新一个可识别帧计数器（分别用普通 GDI 重绘和 DirectComposition/DirectX 路径）；destination 端只保持一次 thumbnail 注册，不周期性重复设置 properties。每种状态分别记录：注册 HRESULT、DwmQueryThumbnailSourceSize、thumbnail 可见性、帧计数变化。这样可以区分“注册失败”“源帧没有更新”和“thumbnail 属性没有刷新”。

同时记录：
- Windows build、DWM 状态、窗口 HWND / owner / IsWindowVisible / IsIconic / DWMWA_CLOAKED 状态与 GetWindowRect；
- DWM thumbnail 是否仍可见、帧计数是否前进；
- 恢复显示后是否自动恢复实时更新；
- 不同渲染路径（GDI、DirectComposition、DirectX）是否有差异。

## 当前可行性判断

在“不使用 WGC、不移动窗口位置”的限制下：

- **继续调整 DWM thumbnail properties：** 只能改变目标端显示属性；若实验确认 source surface 已停止变化，它不能凭空生成新帧。
- **调用 DwmFlush：** 只能等待 DWM 合成，不会命令源应用绘制。
- **Iconic thumbnail API：** 只能提供静态位图，且需要目标窗口自身响应 DWM 消息；不能替第三方窗口生成实时帧。
- **PrintWindow：** 可作为静态捕获路径，但不是 Alt+Tab 使用的连续 DWM thumbnail，也不保证所有应用支持。
- **最值得先做的事：** 完成上述状态矩阵实验，特别把“屏幕外”与“隐藏 / 最小化 / cloak”分开测。没有实验结果前，不应认定 parked window 停帧就是 DWM 不支持屏幕外 source，也不建议继续提交猜测性的 DWM ABI 或刷新调用改动。

## 参考资料

1. Microsoft Learn — [DWM Thumbnail Overview](https://learn.microsoft.com/en-us/windows/win32/dwm/thumbnail-ovw)：明确说明 DWM thumbnails 是动态持续连接，并列出 Alt+Tab 与任务栏预览场景。
2. Microsoft Learn — [DwmRegisterThumbnail](https://learn.microsoft.com/en-us/windows/win32/api/dwmapi/nf-dwmapi-dwmregisterthumbnail)：建立源窗口和目标窗口之间的关系。
3. Microsoft Learn — [WM_DWMSENDICONICTHUMBNAIL](https://learn.microsoft.com/en-us/windows/win32/dwm/wm-dwmsendiconicthumbnail)：DWM 请求应用提供静态 iconic thumbnail 的条件和流程。
4. Microsoft Learn — [DwmSetIconicThumbnail](https://learn.microsoft.com/en-us/windows/win32/api/dwmapi/nf-dwmapi-dwmseticonicthumbnail)：设置静态 iconic thumbnail。
5. Microsoft Learn — [DwmSetIconicLivePreviewBitmap](https://learn.microsoft.com/en-us/windows/win32/api/dwmapi/nf-dwmapi-dwmseticoniclivepreviewbitmap)：设置任务栏/Alt+Tab 可用的静态全尺寸预览。
6. Microsoft Learn — [DWM Messages](https://learn.microsoft.com/en-us/windows/win32/dwm/dwm-messages)：DWM 消息列表。\n8. Microsoft Learn — [WINDOWPOS / SWP_NOREDRAW](https://learn.microsoft.com/en-us/windows/win32/api/winuser/ns-winuser-windowpos)：SWP_NOREDRAW 只规定此次窗口位置操作的重绘行为。
8. 研究线索（非 Microsoft 契约）— [dumb-alt-tab research](https://github.com/skeeto/dumb-alt-tab/blob/master/docs/alt-tab-research.md)：第三方 Alt+Tab 替代实现对窗口枚举、foreground hook、DWM thumbnail 与 PrintWindow 的拆解；只作交叉参考，不视为 Windows Shell 内部实现的权威说明。

## 第三轮：Alt+Tab 的窗口集合、预览来源与冻结表示

### 1. Alt+Tab 至少包含两个不同子系统

应将“哪些窗口出现在 Alt+Tab”与“选中窗口时显示什么画面”分开：

- **窗口集合 / MRU / 激活**：决定候选窗口、顺序、前台切换与恢复行为。
- **预览呈现**：决定缩略图和选中项的大图从哪里来、是否动态更新。

第三方经典 Alt+Tab 替代实现的研究给出一套可行的近似枚举流程：EnumWindows；结合 WS_EX_TOOLWINDOW / WS_EX_APPWINDOW；沿 GA_ROOTOWNER 与 GetLastActivePopup 处理 owner/弹出窗口；检查 DWMWA_CLOAKED；通过 EVENT_SYSTEM_FOREGROUND 维护 MRU；最后用 DwmRegisterThumbnail 显示实时预览。该研究是有价值的 Windows 10/11 实作观察，但不是 Shell 的官方算法说明，也不能证明现代系统 Alt+Tab 内部完全采用同样流程。

对 Stage Manager 的启发：如果要对照 Alt+Tab，不能只看 DWM thumbnail。还要记录窗口是否会被 Shell 视为可切换窗口，以及它是否被 cloak / 位于非当前虚拟桌面。窗口被过滤出 Alt+Tab 列表，与它的 DWM thumbnail 是否仍能更新，是两个不同问题。

### 2. 虚拟桌面与 cloak 是独立维度

DWMWA_CLOAKED 可报告窗口被应用、Shell 或 owner 继承方式 cloak。Cloak 不是简单的“移到屏幕外”，也不等同于最小化。Shell 可用 cloak 表达窗口在当前桌面不可见等状态。

公开 IVirtualDesktopManager 提供 IsWindowOnCurrentVirtualDesktop 查询；更深入的虚拟桌面内部 COM（例如 Immersive Shell 的 IVirtualDesktopManagerInternal）属于未公开接口，IID/ABI 会随 Windows build 改变，不应作为稳定修复依赖。

因此实验矩阵应同时记录：
- GetWindowRect 是否在虚拟屏幕边界内；
- IsWindowVisible / IsIconic；
- DWMWA_CLOAKED 的值；
- IVirtualDesktopManager::IsWindowOnCurrentVirtualDesktop；
- DWM thumbnail 中帧计数是否继续变化。

不能把“Alt+Tab 不显示该窗口”直接解释为“DWM 不再更新该窗口”。

### 3. 新发现：DWMWA_FREEZE_REPRESENTATION

Microsoft 的 DWMWINDOWATTRIBUTE 文档列出 DWMWA_FREEZE_REPRESENTATION：设置后冻结窗口当前 thumbnail image，不再让 thumbnail 随窗口内容更新。

这与本项目的故障表象高度相关，值得作为实验变量，但当前代码搜索没有发现项目设置该属性的调用。因此：
- 目前没有证据表明 Stage Manager 主动冻结了 source representation；
- 应在独立实验中显式比较该属性 FALSE / TRUE / FALSE；
- 每轮实验都要确保属性状态可读回或由测试程序记录，避免把冻结状态误判为窗口停绘；
- 不应在产品代码里贸然设置该属性；它的语义是冻结，不是刷新。

### 4. 对现有代码注释的准确性提醒

当前 `stage_mgr_go/internal/winapi/thumbnail.go` 的 Thumbnail 注释写着“live ... even while the window is off the desktop”。这句话超出了公开 API 文档能够保证的范围。DWM thumbnail 文档说明它是动态关系，但没有承诺 source HWND 位于屏幕外时仍持续收到新帧。

这只是注释准确性问题，不构成已确认的运行时 bug。本轮按“只继续研究 .md”的要求，不修改程序代码；后续如改注释，应改成“DWM 合成的动态窗口预览；source 的更新行为取决于窗口状态与系统行为”，避免把屏幕外实时更新写成保证。

### 5. 更新后的最小实验设计

使用自有测试窗口（每 100ms 绘制递增帧编号），目标端只注册一次 DWM thumbnail，不周期性调用 DwmUpdateThumbnailProperties。测试程序至少提供两种 source 渲染路径：GDI 定时重绘，以及 DirectComposition / DirectX present。

按以下顺序测试，每项恢复到正常显示后再进入下一项：

| 变量 | 操作 | 必须记录 |
|---|---|---|
| 基线 | 正常可见 | 帧编号、thumbnail 画面 |
| 遮挡 | 被另一个不透明窗口完全覆盖 | 帧编号、thumbnail 画面 |
| 屏幕外 | 移出虚拟屏幕范围 | 坐标、帧编号、thumbnail 画面 |
| 隐藏 | SW_HIDE | IsWindowVisible、帧编号、thumbnail 画面 |
| 最小化 | SW_MINIMIZE | IsIconic、帧编号、thumbnail 画面 |
| Cloak | DWMWA_CLOAK | DWMWA_CLOAKED、帧编号、thumbnail 画面 |
| 虚拟桌面 | 切换到另一桌面 | IsWindowOnCurrentVirtualDesktop、cloaked 状态、帧编号 |
| 冻结表示 | DWMWA_FREEZE_REPRESENTATION TRUE/FALSE | 属性值、帧编号、thumbnail 画面 |

每个状态要重复多轮，并分别对 GDI 与 DirectComposition/DirectX 测试。记录 Windows edition/build、DWM、显示器数量、DPI、源窗口样式、owner/root-owner、注册 HRESULT 和恢复后是否自动恢复动态更新。

**判读规则：**
- 帧编号本身停止增长：源应用/渲染路径没有继续提交新内容，不能归因于 thumbnail 属性更新。
- 帧编号增长而 DWM thumbnail 冻结：重点检查 DWM 表示冻结、cloaking、source 可见性及系统合成策略。
- 只有屏幕外状态冻结，而隐藏/最小化/cloak 结果不同：说明“屏幕外”是独立影响因素，不能用 SW_HIDE 或最小化实验代替。
- 所有状态都动态更新：回到 Stage Manager 实际窗口样式、owner、parking 坐标、SWP_NOREDRAW、渲染框架与属性设置逐项对照。
- 恢复可见后仍不恢复：进一步检查测试程序是否因状态转换漏掉重绘 / present，而不是先假设 DWM thumbnail 关系损坏。

### 6. 本轮结论

目前最有价值的研究结论不是“Alt+Tab 有一个可调用的隐藏实时预览 API”，而是：
1. Alt+Tab 的候选窗口管理和 thumbnail 呈现是两个问题；
2. cloak / 虚拟桌面状态不能与屏幕外位置混为一谈；
3. DWMWA_FREEZE_REPRESENTATION 是一个应排除的冻结因素，但本项目尚无调用证据；
4. DWM thumbnail 动态关系并不等于公开承诺所有 source 状态下都持续刷新；
5. 下一步应运行可复现的状态矩阵，而不是再加 DwmUpdateThumbnailProperties / DwmFlush 调用。

## 第三轮新增参考资料

9. Microsoft Learn — [DWMWINDOWATTRIBUTE](https://learn.microsoft.com/en-us/windows/win32/api/dwmapi/ne-dwmapi-dwmwindowattribute)：DWMWA_CLOAKED 与 DWMWA_FREEZE_REPRESENTATION 的定义。
10. Microsoft Learn — [IVirtualDesktopManager](https://learn.microsoft.com/en-us/windows/win32/api/shobjidl_core/nn-shobjidl_core-ivirtualdesktopmanager)：公开虚拟桌面查询接口。
11. 研究线索（非 Microsoft 契约）— [Win32 API Reference: Implementing a Classic-Style Alt-Tab Switcher on Windows 10/11](https://github.com/skeeto/dumb-alt-tab/blob/master/docs/alt-tab-research.md)：窗口枚举、MRU、cloaking 与 DWM thumbnail 的组合实践。
12. Microsoft Learn — [DWM Thumbnail Overview](https://learn.microsoft.com/en-us/windows/win32/dwm/thumbnail-ovw)：动态 thumbnail 关系及 Alt+Tab 历史说明。


## 第四轮：独立 DWM 实验程序

已新增一个只作用于自身测试窗口的最小实验程序：

- 源码：`stage_mgr_go/cmd/dwmthumb-lab/main_windows.go`
- 使用说明：`stage_mgr_go/cmd/dwmthumb-lab/README.md`
- 运行：在 Windows 上进入 `stage_mgr_go`，执行 `go run ./cmd/dwmthumb-lab`。

程序创建一个 GDI 源窗口，每 100ms 递增帧编号并改变背景颜色；另一个目标窗口只注册一次 DWM thumbnail。没有 WGC，也没有定时重复调用 DwmUpdateThumbnailProperties。快捷键可分别测试 SW_HIDE、最小化、DWMWA_CLOAK，以及 DWMWA_FREEZE_REPRESENTATION 开关。

### 重要的安全边界

实验程序只对自己创建的 source HWND 调用隐藏、最小化、cloak 和 freeze；不会枚举、移动、隐藏、最小化或 cloak 其他进程的窗口。按照“不动窗口位置”的约束，本版没有实现屏幕外移动测试。遮挡测试要求用户手动用另一个窗口盖住实验 source，不需要程序移动 source。

### 属性编号核对

Microsoft 当前 DWMWINDOWATTRIBUTE 枚举顺序为：
- DWMWA_CLOAK = 13
- DWMWA_CLOAKED = 14（只读）
- DWMWA_FREEZE_REPRESENTATION = 15

**注意：** 枚举从 DWMWA_NCRENDERING_ENABLED = 1 开始计数，不能直接把 C 枚举从 0 开始的数组下标当作属性值。实验程序应使用真正的属性数值 13 和 15。请以目标 Windows SDK 头文件和 Microsoft Learn 为准。

### 当前实验程序的覆盖范围

第一版只测 GDI 定时重绘，不代表 DirectComposition / DirectX 的 present 行为。实验结果必须同时观察源窗口本身的帧编号和 DWM thumbnail：源窗口画面不变时，不能据此断定 DWM 缩略图传输冻结。后续若 GDI 测试确认有差异，再扩展 DirectComposition/DirectX source。

### 运行记录模板

每次测试记录：
- Windows edition、版本、OS build、DPI、显示器数量；
- 测试按键与 source 状态（visible / hidden / iconic / cloaked / freeze）；
- source 窗口帧编号是否继续变化；
- thumbnail 帧编号是否继续变化；
- 恢复后是否自动恢复；
- 是否重启过实验程序，以及 DWM 是否重新注册 thumbnail。

程序本身不自动判断“冻结”，避免将系统动画、窗口未重绘或实验窗口被遮挡误判成 DWM 缩略图故障。
