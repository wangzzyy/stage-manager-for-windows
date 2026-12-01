# Windows Alt+Tab 与 DWM 窗口预览研究

> 状态：第一轮资料研究（2026-12-01）。这是 API/架构层面的结论，尚未代表已在本项目目标 Windows 版本上完成实验。
>
> 约束：不使用 Windows Graphics Capture（WGC）；不通过移动窗口位置来刷新预览。

## 结论先行

1. **Windows 经典 Alt+Tab 的实时缩略图与 DWM thumbnail 机制直接相关。** Microsoft 的 DWM Thumbnail Overview 明确把任务栏 hover 和 Alt+Tab 列为动态缩略图的使用场景，并将缩略图描述为源窗口到目标窗口的动态、持续连接，而不是一次性截图。
2. **DwmRegisterThumbnail / DwmUpdateThumbnailProperties 负责建立和配置显示关系，不负责让源窗口重新绘制。** 注册关系成功不等于源窗口此刻有新帧可供 DWM 合成。
3. **最小化窗口是另一条路径。** 对设置了 DWMWA_HAS_ICONIC_BITMAP 的窗口，DWM 可通过 WM_DWMSENDICONICTHUMBNAIL 请求静态缩略图，应用再用 DwmSetIconicThumbnail 提供位图；Alt+Tab 聚焦时的放大预览也可能通过 WM_DWMSENDICONICLIVEPREVIEWBITMAP / DwmSetIconicLivePreviewBitmap 提供静态预览。这不是持续视频流。
4. **目前没有查到公开 Win32 API 能命令 Windows Shell 的 Alt+Tab 为另一个进程的任意窗口持续生成帧。** Shell 自己的任务切换器实现细节不是公开 API 契约；公开给应用的 DWM thumbnail API 才是可依赖的接口。
5. 因此，Windows Alt+Tab 能实时显示普通未最小化窗口，并不能证明 DWM 会持续刷新被 Stage Manager 停放到屏幕外的源窗口。若源窗口没有继续提交新画面，重复调用 DwmUpdateThumbnailProperties 也不会制造新内容。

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
- DWM 文档把这种关系描述为动态持续连接，但没有承诺窗口被移到可见桌面之外、被 cloak 或以其他方式停止合成后，仍会持续产生新帧。

### B. Iconic thumbnail（最小化/图标化表示）

如果窗口声明 DWMWA_HAS_ICONIC_BITMAP，且 DWM 正在显示它的 iconic representation，DWM 可发送 WM_DWMSENDICONICTHUMBNAIL。窗口响应消息生成一个受尺寸限制的静态 bitmap，再调用 DwmSetIconicThumbnail。

这条机制的限制：
- 它是由 DWM 按需请求的静态图，不是持续帧流。
- 文档描述的触发条件是 DWM 正在显示 iconic representation；不能把它当成普通未最小化窗口的后台刷新 API。
- DwmInvalidateIconicBitmaps 可使缓存的 iconic 位图失效，但仍然只是触发重新请求静态位图，不会自动捕获窗口画面。

### C. Live Preview / Peek（Alt+Tab 聚焦项或任务栏预览）

WM_DWMSENDICONICLIVEPREVIEWBITMAP 与 DwmSetIconicLivePreviewBitmap 用于提供窗口或 tab 的全尺寸预览。Microsoft 文档明确说明，Alt+Tab 窗口获得焦点时也可能显示此预览。

注意命名中的 Live 容易误解：此 API 设置的是 bitmap；文档允许它是 snapshot 或 iconic representation，并非连续视频流。并且只有预览正在被查看时，设置的 bitmap 才会被使用。

## 与 Stage Manager 当前实现对照

| 场景 | 当前项目行为 | 对预览的影响 |
|---|---|---|
| 当前舞台窗口 | 窗口留在桌面可见区域 | DWM 有机会持续获得正常合成帧 |
| 非当前舞台窗口 | parking.Service.Park 把窗口移到桌面外；停车 flags 含 SWP_NOREDRAW | 源窗口可能不再产生新的可见合成内容，DWM thumbnail 可能停留在旧帧 |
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

## 下一轮需要做的验证（不先改产品行为）

建议在独立实验程序中，对同一个测试窗口建立 DWM thumbnail，并记录每种状态下缩略图是否继续变化：

1. 窗口正常显示、被另一个窗口遮挡。
2. 窗口移出虚拟屏幕边界（只在实验程序中测试，不改变 Stage Manager 行为）。
3. 窗口最小化。
4. 窗口通过 DWMWA_CLOAK cloak（若可控）。
5. 窗口位于另一个 Windows 虚拟桌面。
6. 窗口恢复正常显示。

测试窗口每 100ms 更新一个可识别帧计数器；destination 端只保持一次 thumbnail 注册，不周期性重复设置 properties。这样可以区分“源帧没有更新”和“thumbnail 属性没有刷新”。

同时记录：
- Windows build、DWM 状态、窗口 HWND / owner / visibility / iconic / cloaked 状态；
- DWM thumbnail 是否仍可见、帧计数是否前进；
- 恢复显示后是否自动恢复实时更新；
- 不同渲染路径（GDI、DirectComposition、DirectX）是否有差异。

## 当前可行性判断

在“不使用 WGC、不移动窗口位置”的限制下：

- **继续调整 DWM thumbnail properties：** 不能解决源窗口不提交新帧的问题。
- **调用 DwmFlush：** 只能等待 DWM 合成，不会命令源应用绘制。
- **Iconic thumbnail API：** 只能提供静态位图，且需要目标窗口自身响应 DWM 消息；不能替第三方窗口生成实时帧。
- **PrintWindow：** 可作为静态捕获路径，但不是 Alt+Tab 使用的连续 DWM thumbnail，也不保证所有应用支持。
- **最值得先做的事：** 完成上述状态矩阵实验，尤其验证“被移出屏幕”与“被 cloak”对 DWM 源帧的影响，再决定是否存在不改变位置的窗口状态方案。没有实验结果前，不建议继续提交猜测性的 DWM ABI 或刷新调用改动。

## 参考资料

1. Microsoft Learn — [DWM Thumbnail Overview](https://learn.microsoft.com/en-us/windows/win32/dwm/thumbnail-ovw)：明确说明 DWM thumbnails 是动态持续连接，并列出 Alt+Tab 与任务栏预览场景。
2. Microsoft Learn — [DwmRegisterThumbnail](https://learn.microsoft.com/en-us/windows/win32/api/dwmapi/nf-dwmapi-dwmregisterthumbnail)：建立源窗口和目标窗口之间的关系。
3. Microsoft Learn — [WM_DWMSENDICONICTHUMBNAIL](https://learn.microsoft.com/en-us/windows/win32/dwm/wm-dwmsendiconicthumbnail)：DWM 请求应用提供静态 iconic thumbnail 的条件和流程。
4. Microsoft Learn — [DwmSetIconicThumbnail](https://learn.microsoft.com/en-us/windows/win32/api/dwmapi/nf-dwmapi-dwmseticonicthumbnail)：设置静态 iconic thumbnail。
5. Microsoft Learn — [DwmSetIconicLivePreviewBitmap](https://learn.microsoft.com/en-us/windows/win32/api/dwmapi/nf-dwmapi-dwmseticoniclivepreviewbitmap)：设置任务栏/Alt+Tab 可用的静态全尺寸预览。
6. Microsoft Learn — [DWM Messages](https://learn.microsoft.com/en-us/windows/win32/dwm/dwm-messages)：DWM 消息列表。
7. 研究线索（非 Microsoft 契约）— [dumb-alt-tab research](https://github.com/skeeto/dumb-alt-tab/blob/master/docs/alt-tab-research.md)：第三方 Alt+Tab 替代实现对窗口枚举、foreground hook、DWM thumbnail 与 PrintWindow 的拆解；只作交叉参考，不视为 Windows Shell 内部实现的权威说明。
