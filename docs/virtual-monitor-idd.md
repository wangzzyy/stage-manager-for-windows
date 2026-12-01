# 虚拟显示器停放方案（IDD）

本分支从 PR #90 的提交 `aac797ef594969c2fc3fe8991412c90010a3103a` 开始。

## 目标与非目标

目标：非当前舞台的顶层窗口及其 owned dialogs 停放在 Windows 枚举到的专用虚拟显示器上。窗口必须处于有效显示器的显示坐标内；不能用负坐标、超出所有显示器的坐标、最小化、`SW_HIDE`、DWM Cloak 或 Windows 虚拟桌面替代。

窗口 HWND 保持不变。舞台切换时记录原始窗口矩形、原显示器设备路径、窗口状态和 owner 关系；回到舞台时恢复窗口位置、大小、最大化状态与原有 z-order 交接语义。崩溃恢复日志必须能在虚拟显示器不可用时安全回退到最近的物理显示器。

非目标：驱动不承担桌面采集、远程桌面或画面编码。它只提供一个可由 Windows 桌面合成器使用的间接显示目标。

## 架构

1. **IDD（独立的 C++ / UMDF 项目）**
   - 基于微软 Windows Driver Samples 的 IddSample / IddCx。
   - 报告一个稳定身份、明确 EDID、受支持的分辨率/刷新率的虚拟 monitor。
   - 处理设备 D0 启停、monitor arrival/departure、mode commit、swap-chain assign/unassign。
   - swap-chain 处理线程必须及时完成每帧处理并释放 surface；不能在回调中阻塞。
   - INF、DeviceGroupId、设备诊断信息和签名包按生产要求配置，不能直接发布微软示例 INF。

2. **安装器 / 生命周期**
   - 管理员确认后安装签名的驱动包并创建/启用软件设备。
   - 应用启动时等待显示器枚举到指定设备身份；退出时先恢复所有 HWND，再移除/禁用虚拟设备。
   - 驱动安装失败、设备离线或被用户禁用时，不得将窗口送到无效坐标；停放服务必须拒绝进入 IDD 模式并明确回退/报错。
   - 卸载时先执行应用的 `--quit` 恢复流程，再移除驱动。

3. **Go Win32 适配层**
   - `winapi.Monitors()` 识别虚拟显示器的稳定设备身份，不能仅依赖 `\\.\DISPLAYn` 序号。
   - 增加读取显示器设备接口/monitor device path、确认设备存在、查找目标工作区的能力。
   - `parking.Service` 注入停放目标策略：IDD 可用时使用虚拟显示器的有效工作区；否则不允许采用旧的桌面外坐标作为成功路径。
   - journal 记录版本、目标设备身份、原显示器、原窗口矩形、owner、时间；旧版 journal 仍可读取并按安全策略恢复。
   - owned dialogs 和 shadow windows 与 owner 一起停放；`Lift`、`Lower`、`Rehome`、`RestoreAll`、`Chase`、peek 与看门狗恢复路径必须统一使用同一目标策略。

## 关键实现约束

- `VirtualScreen()` 只是所有当前显示器的外接矩形，不会创建虚拟显示器。
- 仅创建 IDD monitor 还不够：必须验证 Windows 的显示拓扑确实为它分配了独立有效矩形，且窗口移动后 `MonitorFromWindow` 返回目标 monitor。
- 不要假设虚拟显示器在所有 Windows 版本、GPU、混合 DPI 和睡眠恢复场景下都有相同坐标；每次设备到达/移除、显示拓扑变化后都重新枚举。
- 虚拟显示器是桌面扩展目标。用户可能在 Windows「显示设置」里看到它；产品需清楚说明这一点。
- 窗口移入目标显示器后，需在真实 Windows 环境验证应用是否仍能正常重绘、输入、无障碍、截图、DWM thumbnail、任务栏预览和跨显示器 DPI 行为。应用可能自行检测显示器或拒绝在非主显示器运行，不能承诺所有程序都不察觉。

## 分阶段交付

- [x] 从 PR #90 HEAD 建立隔离功能分支。
- [x] 记录 IDD / parking 的设计边界和恢复要求。
- [ ] 集成并裁剪微软 IddSample，形成可构建的 UMDF 驱动工程。
- [ ] 实现软件设备安装/移除及签名驱动包。
- [ ] 实现 Win32 虚拟显示器稳定识别与拓扑等待。
- [ ] 将 parking 的 off-screen spot 策略替换为虚拟显示器工作区策略。
- [ ] 扩展 journal 与旧日志兼容恢复。
- [ ] 在 Windows 10/11、单/多显示器、混合 DPI、睡眠恢复、驱动安装失败和强制退出场景验证。

## 验收标准

1. 每个被停放的窗口 `MonitorFromWindow(hwnd)` 都指向 IDD 虚拟显示器；窗口矩形与该显示器矩形相交。
2. 非当前舞台窗口不最小化、不隐藏、不 cloak，HWND 不变。
3. 切换回来时恢复原显示器、原矩形、尺寸和最大化状态。
4. owned dialogs、应用自绘阴影窗口、任务栏 peek、概览、退出和崩溃恢复行为不回归。
5. IDD 被拔除/禁用时，所有已停放窗口都能回到仍连接的物理显示器，不留下不可见窗口。
6. CI 至少验证 Go 代码；驱动包需在具备 WDK/Visual Studio 驱动工具链的 Windows runner 或受控构建机上单独构建并签名。
