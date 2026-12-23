---
title: "Qt 6 摄像头预览与抓拍实战：CMake 模块前缀、枢纽架构、容器尺寸与残帧清除"
description: "围绕 Qt 6 Multimedia 模块构建摄像头预览与拍照程序，系统厘清 find_package 组件前缀规则、QMediaDevices 设备枚举、QMediaCaptureSession 中心枢纽架构、无布局容器导致的 100×30 缩画陷阱、停止采集后的最后一帧残留成因与清屏策略，以及 QImageCapture 拍照保存流程。"
date: 2026-12-23
tag: "Qt"
tags:
  - "Qt"
  - "C++"
  - "Multimedia"
  - "CMake"
---

用 Qt 6 写一个支持切换设备、实时预览和拍照保存的摄像头程序，核心代码不过一百行。但真正从零写起时，几乎每一步都会遇到令人意外的阻碍：

- 在 `CMakeLists.txt` 里把模块写成 `Qt6MultimediaWidgets`，结果 CMake 直接报错找不到名为 `Qt6Qt6MultimediaWidgets` 的配置文件。
- 照着旧资料引入 `QCameraInfo` 查摄像头，或去 `QImageCapture` 下找 `setCamera()`，编译器提示找不到对应类和方法。
- 已经给存放摄像头的 `QWidget` 容器设好了 `400×400` 尺寸，程序跑起来后画面坐标对了，显示区域却缩成了一个极小的横条。
- 点击关闭按钮调用 `m_camera->stop()` 后，硬件指示灯灭了，窗口上却定格着最后一帧静止画面，调用 `update()` 也刷不掉。

这些问题表面上分散在构建系统、API 命名、界面布局和渲染缓冲四个角落，背后其实指向同一件事：**Qt 6 对多媒体模块做了面向数据流的彻底重构，同时沿用了 Qt 严格的模块命名规则与控件几何约定**。只要把底层机制的因果理顺，这几个障碍会逐一自然解开。

全文按六个递进步骤展开：

1. **理清 CMake 的 `Qt6` 前缀拼接规则**：解释为什么 `COMPONENTS` 里不能带 `Qt6`，并对照模块查找与目标链接三种写法的边界。
2. **用 `QMediaDevices` 枚举与绑定摄像头设备**：替代已移除的 `QCameraInfo`，把 `QCameraDevice` 存进下拉框并监听热插拔。
3. **理解 `QMediaCaptureSession` 中心枢纽架构**：说明为什么 `QImageCapture` 不再直接绑定 `QCamera`，以及视频预览和拍照抓帧如何共享同一输入源。
4. **解决父容器与 `QVideoWidget` 的尺寸和裁剪陷阱**：拆解无布局下默认 `100×30` 尺寸和相对坐标偏移的原理，给出布局托管与直接对齐两种可靠方案。
5. **消除停止采集后的最后一帧滞留**：从 `QVideoSink` 帧缓存与后端异步停流时序出发，比较空帧刷屏、`activeChanged` 监听和视图隐藏三种做法。
6. **打通 `QImageCapture` 抓拍保存与防御检查**：区分 `captureToFile()` 与 `capture()` 的适用场景，补全就绪状态检查与空指针防护。

## 一、CMake 引入多媒体模块：为什么 `COMPONENTS` 不能带 `Qt6` 前缀

搭建摄像头工程的第一步，是在 `CMakeLists.txt` 中接入 `Multimedia` 与 `MultimediaWidgets` 两个模块。前者提供摄像头采集、设备枚举和图像抓拍，后者提供桌面端视频显示控件 `QVideoWidget`。

初次手写 `find_package` 时，很容易因为习惯了链接目标名，顺手在 `COMPONENTS` 列表里加上 `Qt6` 前缀：

```cmake
# 错误写法：会在底层拼出 Qt6Qt6MultimediaWidgets
find_package(Qt6 6.5 REQUIRED COMPONENTS Core Widgets Multimedia Qt6MultimediaWidgets)

# 正确写法：COMPONENTS 中只写不带前缀的模块名
find_package(Qt6 6.5 REQUIRED COMPONENTS Core Widgets Multimedia MultimediaWidgets)
```

报错的原因很直接。`Qt6Config.cmake` 在解析 `COMPONENTS` 列表时，会遍历每一项 `<Name>`，自动在前面拼上 `Qt6`，再去调用 `find_package(Qt6<Name> ...)` 查找对应的 `Qt6<Name>Config.cmake`。

当列表里已经写了 `Qt6MultimediaWidgets` 时，拼接结果就变成了双重前缀 `Qt6Qt6MultimediaWidgetsConfig.cmake`，系统里自然不存在这个文件。

```sketch title="find_package(Qt6 COMPONENTS ...) 的底层拼接机制与双重前缀报错对比" note="Qt6Config.cmake 会为 COMPONENTS 中的每一项自动补全 Qt6 前缀，再定位对应的模块配置文件。"
<svg viewBox="0 0 704 196">
  <rect class="panel" x="0" y="0" width="704" height="196" rx="12"/>
  <text class="caps" x="24" y="28">CMAKE MODULE RESOLUTION</text>

  <g class="node blue"><rect x="24" y="50" width="168" height="36" rx="4"/><text class="mono mid" x="108" y="68">MultimediaWidgets</text></g>
  <path class="edge" d="M192 68 H242" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="246" y="50" width="152" height="36" rx="4"/><text class="mid" x="322" y="68">自动拼接 Qt6 前缀</text></g>
  <path class="edge" d="M398 68 H446" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="450" y="50" width="230" height="36" rx="4"/><text class="mono mid" x="565" y="68">Qt6MultimediaWidgetsConfig</text></g>

  <g class="node clay"><rect x="24" y="122" width="168" height="36" rx="4"/><text class="mono mid" x="108" y="140">Qt6MultimediaWidgets</text></g>
  <path class="edge hot" d="M192 140 H242" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="246" y="122" width="152" height="36" rx="4"/><text class="mid" x="322" y="140">再次拼接 Qt6 前缀</text></g>
  <path class="edge hot" d="M398 140 H446" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="450" y="122" width="230" height="36" rx="4"/><text class="mono mid" x="565" y="140">Qt6Qt6MultimediaWidgets (失败)</text></g>
</svg>
<svg viewBox="0 0 340 278">
  <rect class="panel" x="0" y="0" width="340" height="130" rx="12"/>
  <text class="caps" x="16" y="24">正确：不带 QT6 前缀</text>
  <g class="node blue"><rect x="16" y="38" width="308" height="32" rx="4"/><text class="mono mid" x="170" y="54">COMPONENTS ... MultimediaWidgets</text></g>
  <path class="edge" d="M170 70 V84" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="16" y="88" width="308" height="30" rx="4"/><text class="mono mid" x="170" y="103">找到 Qt6MultimediaWidgetsConfig</text></g>

  <rect class="panel" x="0" y="146" width="340" height="132" rx="12"/>
  <text class="caps" x="16" y="170">错误：重复写 QT6 前缀</text>
  <g class="node clay"><rect x="16" y="184" width="308" height="32" rx="4"/><text class="mono mid" x="170" y="200">COMPONENTS ... Qt6MultimediaWidgets</text></g>
  <path class="edge hot" d="M170 216 V230" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="16" y="234" width="308" height="30" rx="4"/><text class="mono mid" x="170" y="249">查找 Qt6Qt6MultimediaWidgets 失败</text></g>
</svg>
```

把 Qt 6 CMake 工程中三种常见的模块写法放在一起对照，就不容易混淆：

```data title="Qt 6 CMake 中模块名的三种书写场景对比" note="target_link_libraries 中使用带双冒号的导入目标（Qt6:: 或版本无关别名 Qt::），会自动附带头文件路径与编译定义。"
使用场景 | 写法示例 | 是否带 Qt6 | 作用说明
统一查找入口 | find_package(Qt6 REQUIRED COMPONENTS Multimedia) | 不带 | 由 Qt6Config 自动补全前缀并查找子模块
单独查找模块 | find_package(Qt6Multimedia REQUIRED) | 带（无冒号） | 直接定位单个子包，即统一入口的底层展开形式
链接目标库 | target_link_libraries(app PRIVATE Qt6::Multimedia) | 带双冒号 | 链接 CMake 导入目标，也可写作 Qt::Multimedia
```

完整的摄像头工程 `CMakeLists.txt` 依赖段写法如下：

```cmake
find_package(Qt6 6.5 REQUIRED COMPONENTS Core Widgets Multimedia MultimediaWidgets)

target_link_libraries(Camera
    PRIVATE
        Qt::Core
        Qt::Widgets
        Qt6::Multimedia
        Qt6::MultimediaWidgets
)
```

## 二、枚举系统摄像头并绑定到下拉框与 `QCamera`

模块接入完成后，接下来需要发现系统里可用的摄像头硬件。在 Qt 5 时代，这一步由 `QCameraInfo::availableCameras()` 完成。

Qt 6 移除了 `QCameraInfo`，改为由 `QMediaDevices` 统一枚举音视频输入输出设备。获取所有摄像头只需调用静态方法 `QMediaDevices::videoInputs()`，返回值为 `QList<QCameraDevice>`。

每一个 `QCameraDevice` 封装了单个摄像头的静态描述信息：

- `description()`：面向用户展示的设备名称（例如 `USB2.0 HD`），适合放进界面下拉框。
- `id()`：系统底层唯一标识（`QByteArray`，Linux 下通常对应 `/dev/video0` 等设备路径）。
- `isDefault()`：是否为系统默认视频输入设备；也可直接调用 `QMediaDevices::defaultVideoInput()` 获取默认设备。
- `position()`：摄像头朝向枚举（前置、后置或未指定）。
- `videoFormats()`：返回 `QList<QCameraFormat>`，可读取该设备支持的所有分辨率、帧率范围和像素格式。

为了后续切换设备时不用拿字符串反查，可以直接借用 `QComboBox::addItem(text, userData)` 把整个 `QCameraDevice` 对象存入下拉项的用户数据中：

```cpp
QList<QCameraDevice> cameras = QMediaDevices::videoInputs();
if (cameras.isEmpty()) {
    qDebug() << "No available camera found";
}

QComboBox *comboBoxList = new QComboBox(this);
for (const QCameraDevice &cam : cameras) {
    comboBoxList->addItem(cam.description(), QVariant::fromValue(cam));
}
```

创建 `QCamera` 对象时，需要把它声明为窗口类的成员变量（如 `QCamera *m_camera = nullptr;`），方便后续的启动、停止和切换操作。初始化前务必检查列表非空，避免越界或空设备错误：

```cpp
if (!cameras.isEmpty()) {
    QCameraDevice selectedCam = comboBoxList->currentData().value<QCameraDevice>();
    m_camera = new QCamera(selectedCam, this);
}
```

如果程序需要在运行期间响应 USB 摄像头热插拔，则不能只调用静态方法，还必须实例化一个 `QMediaDevices` 对象作为父对象的子项，连接它的 `videoInputsChanged` 信号来刷新下拉框。切换摄像头时，也无需销毁重建 `QCamera`，只需对已有对象调用 `m_camera->setCameraDevice(cam)` 即可完成平滑切换。

## 三、理解 Qt 6 的中心枢纽架构：`QMediaCaptureSession`

拿到 `QCamera` 之后，很自然会想到如何让画面显示在 `QVideoWidget` 上、又如何把画面交给 `QImageCapture` 去拍照。

很多开发者在这个环节会卡住，因为他们在 `QCamera` 下找不到 `setViewfinder()`，在 `QImageCapture` 下也找不到 `setCamera()`。

这正是 Qt 6 多媒体架构最重要的变化。Qt 5 采用的是以 `QCamera` 为核心的直连模式，预览视图和抓拍器各自挂在摄像头对象上。Qt 6 则引入了 **`QMediaCaptureSession`（媒体采集会话）** 作为中心枢纽，彻底解耦了“采集输入”和“消费输出”：

- **输入端**：通过 `setCamera()` 接入视频源，通过 `setAudioInput()` 接入麦克风。
- **输出端**：通过 `setVideoOutput()` 接入 `QVideoWidget`（或 `QVideoSink`）进行实时预览，通过 `setImageCapture()` 接入 `QImageCapture` 进行静态拍照，通过 `setRecorder()` 接入 `QMediaRecorder` 进行录像。

```sketch title="Qt 5 直连模式与 Qt 6 QMediaCaptureSession 中心枢纽架构对比" note="在 Qt 6 中，QCamera、QVideoWidget 与 QImageCapture 彼此不直接引用，全部通过 QMediaCaptureSession 统一路由。"
<svg viewBox="0 0 704 224">
  <rect class="panel" x="0" y="0" width="276" height="224" rx="12"/>
  <text class="caps" x="20" y="26">QT 5 直连模式（已废弃）</text>
  <g class="node plain"><rect x="20" y="96" width="84" height="36" rx="4"/><text class="mono mid" x="62" y="114">QCamera</text></g>
  <path class="edge dash" d="M104 114 H126 V70 H148" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="152" y="52" width="104" height="36" rx="4"/><text class="small mid" x="204" y="70">setViewfinder()</text></g>
  <path class="edge dash" d="M104 114 H126 V158 H148" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="152" y="140" width="104" height="36" rx="4"/><text class="small mid" x="204" y="158">ImageCapture(cam)</text></g>

  <rect class="panel" x="284" y="0" width="420" height="224" rx="12"/>
  <text class="caps" x="304" y="26">QT 6 中心枢纽模式（推荐）</text>
  <g class="node clay"><rect x="302" y="96" width="84" height="36" rx="18"/><text class="mono mid" x="344" y="114">QCamera</text></g>
  <path class="edge" d="M386 114 H408" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="412" y="86" width="116" height="56" rx="4"/><text class="mid" x="470" y="106">CaptureSession</text><text class="small mid" x="470" y="126">统一调度数据流</text></g>

  <path class="edge" d="M528 104 H546 V64 H562" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="566" y="46" width="122" height="36" rx="4"/><text class="mono mid" x="627" y="64">QVideoWidget</text></g>

  <path class="edge" d="M528 114 H562" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="566" y="96" width="122" height="36" rx="4"/><text class="mono mid" x="627" y="114">QImageCapture</text></g>

  <path class="edge dash" d="M528 124 H546 V164 H562" marker-end="url(#arrow)"/>
  <g class="node violet"><rect x="566" y="146" width="122" height="36" rx="4"/><text class="mono mid" x="627" y="164">QMediaRecorder</text></g>
</svg>
<svg viewBox="0 0 340 284">
  <rect class="panel" x="0" y="0" width="340" height="284" rx="12"/>
  <text class="caps" x="16" y="24">QT 6 QMEDIACAPTURESESSION 枢纽架构</text>

  <g class="node clay"><rect x="96" y="40" width="148" height="34" rx="17"/><text class="mono mid" x="170" y="57">QCamera (视频输入)</text></g>
  <path class="edge" d="M170 74 V102" marker-end="url(#arrow)"/>
  <text class="small mute" x="180" y="92">setCamera()</text>

  <g class="node blue"><rect x="56" y="106" width="228" height="44" rx="4"/><text class="mono mid" x="170" y="122">QMediaCaptureSession</text><text class="small mid" x="170" y="140">统一管理输入与多路输出</text></g>

  <path class="edge" d="M100 150 V184 H66 V196" marker-end="url(#arrow)"/>
  <path class="edge" d="M170 150 V196" marker-end="url(#arrow)"/>
  <path class="edge dash" d="M240 150 V184 H274 V196" marker-end="url(#arrow)"/>

  <g class="node teal"><rect x="14" y="200" width="98" height="42" rx="4"/><text class="small b mid" x="63" y="216">QVideoWidget</text><text class="small mid" x="63" y="232">实时预览</text></g>
  <g class="node orange"><rect x="121" y="200" width="98" height="42" rx="4"/><text class="small b mid" x="170" y="216">QImageCapture</text><text class="small mid" x="170" y="232">静态抓拍</text></g>
  <g class="node violet"><rect x="228" y="200" width="98" height="42" rx="4"/><text class="small b mid" x="277" y="216">QMediaRecorder</text><text class="small mid" x="277" y="232">可选录像</text></g>
  <text class="small mute" x="16" y="266">对应绑定：setVideoOutput / setImageCapture / setRecorder</text>
</svg>
```

把常用 API 从 Qt 5 映射到 Qt 6，可以快速排查迁移或查资料时的命名困惑：

```data title="Qt 5 与 Qt 6 摄像头核心 API 对照" note="Qt 6 彻底移除了 QCameraInfo 与 QCameraImageCapture，所有输入输出关系收拢至 QMediaCaptureSession。"
功能环节 | Qt 5 写法（已移除或变更） | Qt 6 写法
枚举摄像头设备 | QCameraInfo::availableCameras() | QMediaDevices::videoInputs()
摄像头设备描述对象 | QCameraInfo | QCameraDevice
绑定预览窗口 | camera->setViewfinder(widget) | session->setVideoOutput(widget)
创建并绑定拍照器 | new QCameraImageCapture(camera) | new QImageCapture + session->setImageCapture()
触发保存到文件 | imageCapture->capture(path) | imageCapture->captureToFile(path)
```

按照这一枢纽模型，把摄像头、预览窗口和抓拍器串联起来只需要五句代码：

```cpp
m_captureSession = new QMediaCaptureSession(this);
m_captureSession->setCamera(m_camera);
m_captureSession->setVideoOutput(m_videoWidget);

m_imageCapture = new QImageCapture(this);
m_captureSession->setImageCapture(m_imageCapture);
```

## 四、为什么设了 `400×400` 画面却只有一条小缝

链路接通后，调用 `m_camera->start()` 就能看到画面。但很多人在用代码手写容器时，会遇到一个非常典型的界面现象：

```cpp
QWidget *camera_Widget = new QWidget(this);
camera_Widget->setGeometry(100, 100, 400, 400);
QVideoWidget *m_videoWidget = new QVideoWidget(camera_Widget);
```

运行后，视频画面确实出现在了 `(100, 100)` 的位置，但整个显示框却缩成了一个宽约 100 像素、高约 30 像素的狭长黑条，中间夹着极小的人像。

原因在于 Qt 控件树的一条基础规则：**在没有安装布局管理器（Layout）的情况下，子控件不会自动调整大小去填满父控件**。

- `m_videoWidget` 作为 `camera_Widget` 的子控件，默认位置位于父容器的 `(0, 0)`，换算到主窗口坐标正好是 `(100, 100)`，所以位置看起来完全正常。
- 但是 `m_videoWidget` 自己既没有被布局接管，也没有显式调用 `resize()` 或 `setGeometry()`，于是沿用了 `QWidget` 的默认后备尺寸 **`100×30`**。

另一个容易紧接着踩上的坑是坐标原点。有人在意识到需要给 `m_videoWidget` 设尺寸后，顺手把父容器的几何参数原样复制了下来：

```cpp
camera_Widget->setGeometry(50, 50, 400, 400);
m_videoWidget->setGeometry(50, 50, 400, 400); // 错误：相对父容器再偏移 50px
```

因为 `setGeometry()` 的前两个参数始终相对于**直接父控件的左上角**，这样写会让视频控件在 `400×400` 的容器内从 `(50, 50)` 开始绘制到 `(450, 450)`，右边和底边各被裁剪掉 50 像素。

```sketch title="父容器与 QVideoWidget 的三种几何关系：默认 100×30、相对偏移裁剪与正确对齐" note="虚线框表示 400×400 的父容器 camera_Widget，实线区域表示子控件 QVideoWidget 的实际绘制范围。"
<svg viewBox="0 0 704 226">
  <rect class="panel" x="0" y="0" width="220" height="226" rx="12"/>
  <text class="caps" x="16" y="24">1. 无布局且未设尺寸</text>
  <rect class="window" x="30" y="42" width="160" height="128" rx="4"/>
  <text class="small mute" x="36" y="160">camera_Widget (400×400)</text>
  <g class="node clay"><rect x="30" y="42" width="76" height="26" rx="2"/><text class="small mid" x="68" y="55">100×30</text></g>
  <text class="small mid" x="110" y="192">坐标对，但缩成小黑条</text>
  <text class="small mute mid" x="110" y="210">未设置 m_videoWidget 大小</text>

  <rect class="panel" x="242" y="0" width="220" height="226" rx="12"/>
  <text class="caps" x="258" y="24">2. 相对坐标再偏移 50</text>
  <rect class="window" x="264" y="42" width="144" height="128" rx="4"/>
  <g class="node orange"><rect x="292" y="70" width="116" height="100" rx="2"/><text class="small mid" x="350" y="114">可见部分</text><text class="small mid" x="350" y="132">(350×350)</text></g>
  <rect class="window" x="292" y="70" width="144" height="128" rx="2"/>
  <text class="small accent mid" x="352" y="210">右/底各超界裁剪 50px</text>

  <rect class="panel" x="484" y="0" width="220" height="226" rx="12"/>
  <text class="caps" x="500" y="24">3. (0,0) 对齐或布局填满</text>
  <rect class="window" x="514" y="42" width="160" height="128" rx="4"/>
  <g class="node teal"><rect x="516" y="44" width="156" height="124" rx="2"/><text class="mid" x="594" y="98">QVideoWidget</text><text class="small mid" x="594" y="118">400×400 完整铺满</text></g>
  <text class="small mid" x="594" y="192">setGeometry(0, 0, 400, 400)</text>
  <text class="small mute mid" x="594" y="210">或交由 QVBoxLayout 管理</text>
</svg>
<svg viewBox="0 0 340 314">
  <rect class="panel" x="0" y="0" width="340" height="94" rx="12"/>
  <text class="caps" x="16" y="22">1. 无布局未设子尺寸</text>
  <rect class="window" x="16" y="32" width="120" height="50" rx="4"/>
  <g class="node clay"><rect x="16" y="32" width="52" height="18" rx="2"/><text class="small mid" x="42" y="41">100×30</text></g>
  <text class="small" x="148" y="52">起点与父容器重合</text>
  <text class="small mute" x="148" y="70">但停留在默认极小尺寸</text>

  <rect class="panel" x="0" y="108" width="340" height="94" rx="12"/>
  <text class="caps" x="16" y="130">2. 子控件仍写 (50, 50)</text>
  <rect class="window" x="16" y="140" width="110" height="50" rx="4"/>
  <g class="node orange"><rect x="34" y="154" width="92" height="36" rx="2"/><text class="small mid" x="80" y="172">被裁剪</text></g>
  <text class="small" x="148" y="160">相对父容器再次偏移</text>
  <text class="small accent" x="148" y="178">右边与底边超出父边界</text>

  <rect class="panel" x="0" y="216" width="340" height="98" rx="12"/>
  <text class="caps" x="16" y="238">3. (0,0) 对齐或布局填满</text>
  <rect class="window" x="16" y="248" width="120" height="52" rx="4"/>
  <g class="node teal"><rect x="18" y="250" width="116" height="48" rx="2"/><text class="small mid" x="76" y="274">完整铺满 400×400</text></g>
  <text class="small" x="148" y="268">起点归零 (0, 0)</text>
  <text class="small mute" x="148" y="286">或装入零边距 QVBoxLayout</text>
</svg>
```

修正这个问题有三种干净的做法，按工程场景选择即可：

1. **直接省去多余外层容器**：`QVideoWidget` 本身继承自 `QWidget`，如果不做额外包装，直接把它的父对象设为 `this` 并设置 `setGeometry(50, 50, 400, 400)` 最简单。
2. **保留容器且固定尺寸**：外层容器定位在主窗口 `(50, 50)`，内部 `QVideoWidget` 的起点写 `(0, 0)`：
   ```cpp
   QWidget *camera_Widget = new QWidget(this);
   camera_Widget->setGeometry(50, 50, 400, 400);   // Container widget allocated for the camera view
   QVideoWidget *m_videoWidget = new QVideoWidget(camera_Widget);
   m_videoWidget->setGeometry(0, 0, 400, 400);     // Active video rendering area of the camera
   ```
3. **保留容器并随窗口自适应缩放（工程推荐）**：给容器安装一个去掉边距的 `QVBoxLayout`，以后即使界面在 Qt Designer 中拖放缩放，画面也会始终严丝合缝地填满容器：
   ```cpp
   QVBoxLayout *layout = new QVBoxLayout(camera_Widget);
   layout->setContentsMargins(0, 0, 0, 0);
   layout->addWidget(m_videoWidget);
   ```

## 五、关闭摄像头后为什么会有最后一帧残留，以及如何刷新

画面正常铺满之后，加上 `start` 和 `stop` 两个控制按钮，很快会碰到下一个现象：调用 `m_camera->stop()` 后，画面定格在关闭前那一刻，没有变黑也没有清空。

原因藏在 `QVideoWidget` 的内部渲染链里。`QVideoWidget` 并不直接持有摄像头句柄，而是通过内部的 `QVideoSink` 接收一帧一帧的 `QVideoFrame` 并绘制到屏幕上。

调用 `m_camera->stop()` 时，底层后端（如 Linux 下的 V4L2/FFmpeg 采集线程）只是停止推送新帧，并不会主动清空 `QVideoSink` 里已经存着的那一帧。因此窗口重绘时，取出的依然是旧帧。

更隐蔽的一点在于**异步停止时序**：在多线程采集后端中，`stop()` 函数返回后，采集线程缓冲区里已经采好的一两帧可能延迟几毫秒才抵达主线程。如果只紧跟着 `stop()` 刷一次空帧，偶尔还是会被迟到的最后一帧覆盖回去。

```sketch title="关闭摄像头后残帧滞留成因与彻底清屏时序对比" note="仅调用 stop() 会让 QVideoSink 保留最后一帧；先解绑会话输出再写入空 QVideoFrame()，可杜绝异步迟到帧回填。"
<svg viewBox="0 0 704 204">
  <rect class="panel" x="0" y="0" width="704" height="204" rx="12"/>
  <text class="caps" x="24" y="26">STOP CAMERA FRAME LIFECYCLE</text>

  <g class="node clay"><rect x="24" y="48" width="132" height="36" rx="4"/><text class="mono mid" x="90" y="66">m_camera-&gt;stop()</text></g>
  <path class="edge hot" d="M156 66 H204" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="208" y="48" width="186" height="36" rx="4"/><text class="mid" x="301" y="66">停止采集，但保留旧帧</text></g>
  <path class="edge hot" d="M394 66 H442" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="446" y="48" width="234" height="36" rx="4"/><text class="mid" x="563" y="66">QVideoSink 画面定格在最后一帧</text></g>

  <g class="node blue"><rect x="24" y="124" width="132" height="44" rx="4"/><text class="mono mid" x="90" y="138">stop() +</text><text class="small mid" x="90" y="156">setVideoOutput(null)</text></g>
  <path class="edge" d="M156 146 H204" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="208" y="124" width="186" height="44" rx="4"/><text class="mono mid" x="301" y="138">setVideoFrame({})</text><text class="small mid" x="301" y="156">向 QVideoSink 写入空帧</text></g>
  <path class="edge" d="M394 146 H442" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="446" y="124" width="234" height="44" rx="4"/><text class="mid" x="563" y="138">画面立刻清空且无回填</text><text class="small mid" x="563" y="156">再次 start 前重新绑定输出即可</text></g>
</svg>
<svg viewBox="0 0 340 278">
  <rect class="panel" x="0" y="0" width="340" height="122" rx="12"/>
  <text class="caps" x="16" y="22">仅调用 STOP()</text>
  <g class="node clay"><rect x="16" y="34" width="308" height="32" rx="4"/><text class="mono mid" x="170" y="50">m_camera-&gt;stop()</text></g>
  <path class="edge hot" d="M170 66 V78" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="16" y="82" width="308" height="28" rx="4"/><text class="small mid" x="170" y="96">QVideoSink 缓存未清，界面定格残帧</text></g>

  <rect class="panel" x="0" y="136" width="340" height="142" rx="12"/>
  <text class="caps" x="16" y="158">解绑输出 + 写入空帧</text>
  <g class="node blue"><rect x="16" y="170" width="308" height="30" rx="4"/><text class="small mid" x="170" y="185">stop() 后 setVideoOutput(nullptr)</text></g>
  <path class="edge" d="M170 200 V212" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="16" y="216" width="308" height="28" rx="4"/><text class="mono mid" x="170" y="230">videoSink()-&gt;setVideoFrame(QVideoFrame())</text></g>
  <text class="small mute mid" x="170" y="264">无异步迟到帧干扰，重新开启时恢复绑定</text>
</svg>
```

根据界面交互需求，有三种常用且可靠的清屏策略：

```data title="关闭摄像头清除最后一帧的三种方案对比" note="前两种方案需要引入 QVideoSink 与 QVideoFrame 头文件；第三种适合关闭后显示占位文字或提示图的界面。"
方案 | 核心调用 | 关闭后视觉效果 | 适用场景
解绑输出并写空帧 | setVideoOutput(nullptr) + setVideoFrame(QVideoFrame()) | 纯黑/默认背景清屏 | 最稳妥，杜绝异步线程迟到帧
监听状态变化清屏 | 连接 QCamera::activeChanged(!active) 写空帧 | 纯黑/默认背景清屏 | 无需在开关按钮中反复解绑重绑
隐藏视频控件 | m_videoWidget->hide() / show() | 露出底层容器或占位提示 | 需展示“摄像头已关闭”占位 UI
```

其中，**解绑输出并写入空帧**与**隐藏视频控件**的完整槽函数写法如下：

```cpp
// 方案一：清空 QVideoSink 缓冲帧（需 #include <QVideoSink> 和 <QVideoFrame>）
connect(btn_stopCamera, &QPushButton::clicked, this, [this, m_videoWidget]() {
    if (!m_camera) return;
    m_camera->stop();
    m_captureSession->setVideoOutput(nullptr);
    if (m_videoWidget->videoSink()) {
        m_videoWidget->videoSink()->setVideoFrame(QVideoFrame());
    }
});

connect(btn_startCamera, &QPushButton::clicked, this, [this, m_videoWidget]() {
    if (!m_camera) return;
    m_captureSession->setVideoOutput(m_videoWidget);
    m_camera->start();
});

// 方案三：隐藏/显示控件（最轻量，方便在底层 container 里放提示文字）
connect(btn_stopCamera, &QPushButton::clicked, this, [this, m_videoWidget]() {
    if (!m_camera) return;
    m_camera->stop();
    m_videoWidget->hide();
});

connect(btn_startCamera, &QPushButton::clicked, this, [this, m_videoWidget]() {
    if (!m_camera) return;
    m_videoWidget->show();
    m_camera->start();
});
```

## 六、用 `QImageCapture` 实现拍照保存与安全防护

预览和启停稳定之后，最后一步是利用已经挂到 `m_captureSession` 上的 `QImageCapture` 完成拍照保存。

`QImageCapture` 提供了两条抓拍路径，对应不同的业务需求：

- **直接落盘：`captureToFile(const QString &fileName)`**。如果传入具体文件路径（例如 `/path/to/photo.jpg`）或已存在的目录路径，Qt 会在后台编码并保存图片；如果传空字符串 `""`，则自动保存到系统默认图片目录。保存完成后会发射 `imageSaved(int id, const QString &fileName)` 信号。
- **抓拍到内存：`capture()`**。不会自动写磁盘，而是通过 `imageCaptured(int id, const QImage &preview)` 信号交出一张 `QImage`。如果界面旁边有一个 `QLabel` 缩略图区域需要即时预览，或者需要对图像做裁剪、加水印再存盘，选用这一条更灵活。

调用抓拍之前，应当先检查 `isReadyForCapture()`，确认摄像头已经启动且当前没有正在进行的抓拍任务；同时建议连接 `errorOccurred` 信号，方便在目录不存在、磁盘无写入权限或编码格式不支持时第一时间定位原因：

```cpp
connect(btn_capture, &QPushButton::clicked, this, [this]() {
    if (m_imageCapture && m_imageCapture->isReadyForCapture()) {
        // 传入明确的文件路径（可结合 QDateTime 生成时间戳文件名防止覆盖）
        QString filePath = QString("/path/to/camera_capture/img_%1.jpg")
                               .arg(QDateTime::currentDateTime().toString("yyyyMMdd_HHmmss"));
        m_imageCapture->captureToFile(filePath);
    }
});

connect(m_imageCapture, &QImageCapture::imageSaved, this, [](int id, const QString &fileName) {
    qDebug() << "Photo saved to:" << fileName;
});

connect(m_imageCapture, &QImageCapture::errorOccurred, this,
        [](int id, QImageCapture::Error error, const QString &errorString) {
            qDebug() << "Capture failed:" << error << errorString;
        });
```

此外，还有一个容易被忽略的细节：当开发机上暂时没有接入摄像头时，`cameras` 列表为空，`m_camera` 会保持为 `nullptr`。因此在调用 `m_camera->start()`、`m_camera->stop()` 或 `m_captureSession->setCamera(m_camera)` 之前，最好都补上一句 `if (m_camera)` 防御判断，避免程序在无硬件环境下直接崩溃。

## 小结

回看开篇那四个看似毫不相干的障碍，其实各自对应着 Qt 6 多媒体开发链路上的一个固定关节：

1. **构建关节**：`find_package(Qt6 COMPONENTS ...)` 自动补全 `Qt6` 前缀，组件名不写 `Qt6`，链接目标写 `Qt6::` 或 `Qt::`。
2. **连接关节**：Qt 6 以 `QMediaCaptureSession` 为中心，通过 `setCamera`、`setVideoOutput`、`setImageCapture` 串起整条采集、预览与抓拍管线。
3. **显示关节**：无布局容器不会自动拉伸子控件，子控件坐标始终相对于直接父容器左上角；使用零边距 `QVBoxLayout` 或 `(0, 0)` 对齐才能让视频完整铺满。
4. **生命周期关节**：停止摄像头不会自动刷新 `QVideoSink` 缓存，结合解绑输出写空帧或视图隐藏，才能彻底消除最后一帧残留。

把这四个关节理清后，无论是后续增加摄像头动态切换、分辨率选择，还是扩展 `QMediaRecorder` 录像功能，都可以直接沿着同一套会话模型平滑往上叠加。
