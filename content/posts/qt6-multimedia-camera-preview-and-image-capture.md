---
title: "Qt 6 摄像头开发入门：用 QMediaCaptureSession 串联设备枚举、实时预览与拍照抓帧"
description: "拆解 Qt 6 Multimedia 重构后的媒体管道架构，演示如何通过 QMediaDevices 枚举摄像头并用 QVariant 绑定下拉框，结合 QCamera、QVideoWidget、QMediaCaptureSession 与 QImageCapture 实现画面预览、启停控制和异步拍照保存，并指出空设备与文件路径常见陷阱。"
date: 2026-12-23
tag: "Qt"
tags:
  - "Qt"
  - "C++"
  - "Multimedia"
  - "Camera"
---

很多开发者在 Qt 6 里照着旧教程写摄像头程序时，第一关就会编译报错：`QCameraInfo` 找不到了，`QCameraViewfinder` 也不存在了，甚至连 `QCamera::setViewfinder()` 都被彻底删掉。

即便翻文档换上了新的类名，写出来的程序仍容易出现两个运行期问题：要么摄像头画面死活不显示，要么点击拍照按钮后既没有看到图片文件，也没有任何错误提示。

这些障碍背后的共同根源在于 **Qt 6 对 `Qt Multimedia` 模块进行了彻底的架构重构**。Qt 5 时代由 `QCamera` 直接挂接预览窗口和拍照对象，到了 Qt 6 全部改为以 **`QMediaCaptureSession` 为中心枢纽的统一媒体管线**——采集输入、画面渲染和静态抓帧三者不再互相直接绑定，而是统一注册到同一个会话中转站上。

下面按五个步骤，把 Qt 6 摄像头预览与拍照抓帧的完整链路搭建起来：

1. **配置 CMake 多媒体模块并建立 Qt 6 管线模型**：理清 `Multimedia` 与 `MultimediaWidgets` 的职责，看懂六个核心类的连接关系。
2. **枚举摄像头设备并与 `QComboBox` 绑定**：用 `QMediaDevices::videoInputs()` 替代旧版 `QCameraInfo`，通过 `QVariant::fromValue` 直接存储设备对象。
3. **挂载预览窗口与中转会话**：将 `QCamera`、`QVideoWidget` 和 `QImageCapture` 统一接入 `QMediaCaptureSession`。
4. **实现摄像头启停与异步拍照保存**：区分画面隐藏与设备释放，掌握 `isReadyForCapture()`、`captureToFile()` 与 `imageSaved` 信号的配合方式。
5. **补齐工程健壮性防御**：解决无摄像头时的空指针崩溃、路径传目录还是传文件名的差异，以及多摄像头动态切换问题。

## 一、CMake 模块接入与 Qt 6 媒体管线架构

Qt 6 将媒体采集能力和界面显示控件拆分在了两个模块中。如果只链接 `Qt6::Multimedia`，创建 `QVideoWidget` 时会直接报头文件或符号缺失错误，因此 `CMakeLists.txt` 必须同时引入 `Multimedia` 和 `MultimediaWidgets`：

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

把整个摄像头程序涉及的六个核心类放到一张图里，它们之间的职责边界和数据流向一目了然：

```sketch title="Qt 6 摄像头媒体管线：QMediaCaptureSession 作为中枢统一串联输入、预览与抓帧" note="Qt 6 移除了 QCamera::setViewfinder()，所有输入输出对象都必须挂载到同一个 QMediaCaptureSession。"
<svg viewBox="0 0 704 206">
  <rect class="panel" x="0" y="0" width="704" height="206" rx="12"/>
  <text class="caps" x="20" y="26">QT 6 MULTIMEDIA 采集管线</text>

  <g class="node violet"><rect x="20" y="48" width="146" height="52" rx="4"/><text class="mid" x="93" y="66">QMediaDevices</text><text class="small mid" x="93" y="84">枚举 QCameraDevice</text></g>
  <path class="edge dash" d="M93 100 V124" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="20" y="128" width="146" height="52" rx="4"/><text class="mid" x="93" y="146">QCamera (输入)</text><text class="small mid" x="93" y="164">start() / stop()</text></g>

  <path class="edge" d="M166 154 H222 V114 H246" marker-end="url(#arrow)"/>

  <g class="node orange"><rect x="250" y="84" width="184" height="60" rx="4"/><text class="mid" x="342" y="105">QMediaCaptureSession</text><text class="small mid" x="342" y="127">媒体中转枢纽</text></g>

  <path class="edge" d="M434 114 H466 V74 H492" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="496" y="48" width="188" height="52" rx="4"/><text class="mid" x="590" y="66">QVideoWidget</text><text class="small mid" x="590" y="84">setVideoOutput() 实时预览</text></g>

  <path class="edge" d="M434 114 H466 V154 H492" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="496" y="128" width="188" height="52" rx="4"/><text class="mid" x="590" y="146">QImageCapture</text><text class="small mid" x="590" y="164">setImageCapture() 拍照存图</text></g>
</svg>
<svg viewBox="0 0 340 330">
  <rect class="panel" x="0" y="0" width="340" height="330" rx="12"/>
  <text class="caps" x="16" y="24">QT 6 摄像头采集管线</text>

  <g class="node violet"><rect x="16" y="38" width="308" height="40" rx="4"/><text class="mid" x="170" y="58">QMediaDevices -&gt; 获取 QCameraDevice</text></g>
  <path class="edge" d="M170 78 V102" marker-end="url(#arrow)"/>

  <g class="node blue"><rect x="16" y="106" width="308" height="40" rx="4"/><text class="mid" x="170" y="126">QCamera (采集输入 · start / stop)</text></g>
  <path class="edge" d="M170 146 V170" marker-end="url(#arrow)"/>

  <g class="node orange"><rect x="16" y="174" width="308" height="44" rx="4"/><text class="mid" x="170" y="196">QMediaCaptureSession (统一中转枢纽)</text></g>

  <path class="edge" d="M90 218 V246" marker-end="url(#arrow)"/>
  <path class="edge" d="M250 218 V246" marker-end="url(#arrow)"/>

  <g class="node teal"><rect x="16" y="250" width="148" height="56" rx="4"/><text class="mid" x="90" y="270">QVideoWidget</text><text class="small mid" x="90" y="290">画面实时预览</text></g>
  <g class="node clay"><rect x="176" y="250" width="148" height="56" rx="4"/><text class="mid" x="250" y="270">QImageCapture</text><text class="small mid" x="250" y="290">拍照抓帧存图</text></g>
</svg>
```

对照表格记住这六个类的分工，后续看 Qt 官方文档就不会混淆：

```data title="Qt 6 摄像头核心类职责速查" note="如果只想快速接入系统默认摄像头，也可以直接用 QMediaDevices::defaultVideoInput() 省去列表筛选。"
类名 | 所属角色 | 典型用途
QMediaDevices | 设备发现 | 静态调用 videoInputs() 枚举当前系统全部可用摄像头
QCameraDevice | 设备描述 | 保存单个摄像头的设备 ID、描述名及支持的分辨率格式
QCamera | 采集源 | 绑定某个 QCameraDevice，执行 start() 开启与 stop() 停止
QVideoWidget | 显示输出 | 嵌入窗口内部，实时渲染摄像头视频流
QImageCapture | 抓帧输出 | 调用 captureToFile() 将当前画面编码保存为图片文件
QMediaCaptureSession | 中转枢纽 | 用 setCamera()、setVideoOutput()、setImageCapture() 串起整条链路
```

## 二、枚举摄像头设备并与 `QComboBox` 绑定

拿到这套架构后，第一步是发现当前主机上有哪些摄像头，并让用户能在下拉框里选择。

在 Qt 6 中，调用静态方法 `QMediaDevices::videoInputs()` 会返回 `QList<QCameraDevice>`。如果只需要默认设备，直接用 `QMediaDevices::defaultVideoInput()` 即可；如果希望提供下拉选择，可以利用 `QComboBox::addItem(text, userData)`，把人类可读的 `cam.description()` 当显示文本，同时用 `QVariant::fromValue(cam)` 把完整的 `QCameraDevice` 结构体存进隐藏数据槽：

```cpp
QList<QCameraDevice> cameras = QMediaDevices::videoInputs();
if (cameras.isEmpty()) {
    qDebug() << "Not Find Camera";
}

QComboBox *comboBoxList = new QComboBox(this);
for (const QCameraDevice &cam : cameras) {
    comboBoxList->addItem(cam.description(), QVariant::fromValue(cam));
}

if (!cameras.isEmpty()) {
    QCameraDevice selectedCam = comboBoxList->currentData().value<QCameraDevice>();
    m_camera = new QCamera(selectedCam, this);
}
```

用 `QVariant::fromValue` 绑定设备对象的好处非常明显：后续无论下拉框切换了哪一项，只需一行 `currentData().value<QCameraDevice>()` 就能直接取出对应硬件描述，不需要再维护额外索引数组或按字符串反查。

## 三、挂载预览窗口与中转会话

创建好 `QCamera` 后，需要准备一个渲染画面的 `QVideoWidget`，再连同 `QImageCapture` 一起挂到 `QMediaCaptureSession` 上。

实际做界面布局时，通常先放置一个容器 `QWidget` 划定摄像头在主窗口中的显示区域，再把 `QVideoWidget` 作为它的子控件铺满该区域：

```cpp
// 1. 创建显示容器与视频渲染控件
QWidget *cameraWidget = new QWidget(this);
cameraWidget->setGeometry(50, 50, 400, 400);

QVideoWidget *videoWidget = new QVideoWidget(cameraWidget);
videoWidget->setGeometry(0, 0, 400, 400);

// 2. 创建中转会话并绑定摄像头、预览输出与拍照抓帧器
m_captureSession = new QMediaCaptureSession(this);
m_captureSession->setCamera(m_camera);
m_captureSession->setVideoOutput(videoWidget);

m_imageCapture = new QImageCapture(this);
m_captureSession->setImageCapture(m_imageCapture);
```

这三行 `setCamera`、`setVideoOutput`、`setImageCapture` 是整条管线的核心开关。少了任何一行，对应支路都不会收到视频帧。

## 四、摄像头启停控制与异步拍照存图

管线连好之后，摄像头并不会自动出画面，必须显式调用 `m_camera->start()`。停止预览时，除了调用 `m_camera->stop()` 释放采集流，往往还会顺手调用 `videoWidget->hide()`，避免窗口上一直残留停止前的最后一帧定格画面；再次点击启动时再 `show()` 并 `start()`：

```cpp
connect(btn_stopCamera, &QPushButton::clicked, this, [this, videoWidget]() {
    if (!m_camera) return;
    m_camera->stop();
    videoWidget->hide();
});

connect(btn_startCamera, &QPushButton::clicked, this, [this, videoWidget]() {
    if (!m_camera) return;
    videoWidget->show();
    m_camera->start();
});
```

拍照抓帧则是一个典型的**异步操作**。点击拍照按钮时，应当先调用 `m_imageCapture->isReadyForCapture()` 确认摄像头已开启且当前没有未完成的抓帧任务，再调用 `captureToFile()`；图片编码落盘完成后，`QImageCapture` 会发射 `imageSaved` 信号给出实际保存路径：

```cpp
connect(btn_capture, &QPushButton::clicked, this, [this]() {
    if (m_imageCapture && m_imageCapture->isReadyForCapture()) {
        // 传入具体文件路径；若传空字符串 ""，Qt 会自动保存到系统默认 Pictures 目录
        m_imageCapture->captureToFile("/path/to/camera_capture/photo_01.jpg");
    }
});

connect(m_imageCapture, &QImageCapture::imageSaved, this,
        [](int id, const QString &fileName) {
            qDebug() << "Photo saved to:" << fileName;
        });
```

如果只需要把拍到的画面直接显示到界面 `QLabel` 或做 OpenCV 内存处理而不想落盘，可以改用 `m_imageCapture->capture()`，并监听 `QImageCapture::imageCaptured(int id, const QImage &preview)` 信号直接拿到内存中的 `QImage`。

## 五、容易踩中的四个实战细节

把上述代码跑通之后，在无硬件机器、连续拍照或多摄像头切换场景下，还有四个工程细节需要提前防住：

1. **没有摄像头时的空指针崩溃**：如果运行环境未插摄像头，`cameras.isEmpty()` 为 `true`，`m_camera` 会保持 `nullptr`。此时点击 `start` 或 `stop` 按钮若未做 `if (!m_camera) return;` 防御，程序会立刻崩溃。
2. **`captureToFile()` 传入已存在目录路径的风险**：`captureToFile(const QString &location)` 期望接收一个**文件名（可省略扩展名，Qt 会自动补 `.jpg`）**或空字符串。如果传入一个已经存在的文件夹路径且未带文件名，后端可能尝试写入同名文件而失败。更稳妥的写法是拼接带时间戳的文件名，例如 `saveDir + "/cap_" + QDateTime::currentDateTime().toString("yyyyMMdd_HHmmss") + ".jpg"`，并同时连接 `QImageCapture::errorOccurred` 信号打印失败原因。
3. **热插拔与多摄像头切换**：如果希望用户切换 `QComboBox` 时实时换用另一颗摄像头，只需监听下拉框的 `currentIndexChanged` 信号，在槽函数中先停掉旧 `m_camera`、用新选中的 `QCameraDevice` 调用 `m_camera->setCameraDevice(newCam)` 再重启即可，无需反复重建整个 `QMediaCaptureSession`。
4. **Linux 权限与后端依赖**：在 Ubuntu 等桌面 Linux 上，当前用户需要拥有 `/dev/video*` 设备读写权限（通常属于 `video` 用户组），且 Qt 6 默认通过 FFmpeg 或 GStreamer 后端驱动摄像头；若找不到设备或无法出流，可先用 `ls -l /dev/video*` 检查设备节点与权限。

回看开篇的困惑，Qt 6 摄像头开发其实并不复杂：只要把旧版“所有功能往 `QCamera` 上堆”的思维切换成“以 `QMediaCaptureSession` 为枢纽连接输入、显示和抓帧”的管线模型，再补齐空设备校验与带时间戳的文件命名，就能快速搭建出一个结构清晰、稳定可靠的摄像头上位机模块。
