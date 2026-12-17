---
title: "Qt 6 入门工程机制：从 CMake 构建、对象树内存管理到 Linux 桌面与控件踩坑"
description: "从 Qt 6 控件只 new 不 delete、Linux 下 setWindowIcon 不显示图标与 QLCDNumber 只显示分秒三个典型现象切入，拆解 CMake 与 MOC/UIC 构建管线、对象树与 centralwidget 机制、信号与槽写法、Wayland 窗口图标边界以及 Qt 6 常用基础工具类。"
date: 2026-12-17
tag: "Qt"
tags:
  - "Qt"
  - "C++"
  - "CMake"
  - "Wayland"
  - "Widgets"
---

初次使用 Qt 6 编写 C++ 桌面程序时，常常会接连碰到三个看似彼此无关的现象：

- 窗口构造函数里不断执行 `new QLabel`、`new QLineEdit`、`new QPushButton`，析构函数里却一个也没有 `delete`，程序运行结束依然没有内存泄漏。
- 传入了真实存在的 `.ico` 路径并调用 `setWindowIcon()`，在 Ubuntu 桌面上运行后，标题栏和任务栏却依然看不到新图标。
- 把完整的 17 位日期时间字符串传给 `QLCDNumber::display()`，数码管屏幕上却只显示出最后 5 位的分和秒。

这三个现象并不是框架的怪癖，而是源于 Qt 桌面程序底层的三层分工：**编译期代码生成（CMake + MOC/UIC）、运行期对象树与事件循环，以及平台抽象层（QPA）与控件默认约束**。只有把这三层边界理清楚，写界面时才能避开“语法没有报错，画面却不对劲”的困境。

下文按五步依次拆解这套工程机制：

1. **工程骨架与构建管线**：看清 `CMakeLists.txt` 如何串联 `AUTOMOC`、`AUTOUIC` 与 `QApplication::exec()` 事件循环。
2. **对象树、中心部件与信号槽**：理解父对象内存回收机制、`QMainWindow` 布局挂接点，以及纯代码与 `.ui` 拖拽两种交互写法的取舍。
3. **基础控件的初始化与默认约束**：梳理 `QLineEdit` 常见配置，并定位 `QLCDNumber` 只显示分秒的底层截断规则。
4. **Linux 桌面图标与 Wayland 边界**：拆解 Ubuntu GNOME + Wayland 下窗口图标不显示的三层原因，给出开发期验证与发布期配置方案。
5. **Qt 6 核心工具类的现代写法**：整理 `QString`、`QDateTime` 以及替代旧版 `qrand()` 的 `QRandomGenerator` 用法，收拢成日常开发自查清单。

## 一、工程骨架：CMake 构建管线与事件循环

一个标准的 Qt 6 Widgets 工程通常由 `CMakeLists.txt`、`main.cpp`、`mainwindow.h`、`mainwindow.cpp` 和 `mainwindow.ui` 五个文件组成。和普通控制台 C++ 程序不同，Qt 在真正进入 C++ 编译器之前，还会多出一道自动代码生成工序。

在 `CMakeLists.txt` 中，核心配置往往只需要短短几行：

```cmake
cmake_minimum_required(VERSION 3.19)
project(my_first_qt_creator LANGUAGES CXX)

find_package(Qt6 6.5 REQUIRED COMPONENTS Core Widgets)
qt_standard_project_setup()

qt_add_executable(my_first_qt_creator
    WIN32 MACOSX_BUNDLE
    main.cpp
    mainwindow.cpp
    mainwindow.h
    mainwindow.ui
)

target_link_libraries(my_first_qt_creator PRIVATE Qt::Core Qt::Widgets)
```

其中 `qt_standard_project_setup()` 是 Qt 6.3 之后推荐的快捷宏。它会自动打开 `AUTOMOC`、`AUTOUIC` 和 `AUTORCC` 三个开关，在构建阶段把 `.ui` 界面文件与带有 `Q_OBJECT` 宏的头文件转译为标准 C++ 代码。

```sketch title="Qt 6 工程在编译期与运行期的两段管线" note="编译期由 UIC 与 MOC 生成标准 C++ 代码，运行期由 QApplication::exec() 持续派发事件。"
<svg viewBox="0 0 704 224">
  <rect class="panel" x="0" y="0" width="444" height="224" rx="12"/>
  <text class="caps" x="20" y="26">BUILD PIPELINE (CMAKE)</text>

  <g class="node violet"><rect x="20" y="48" width="112" height="34" rx="6"/><text class="mono mid" x="76" y="65">mainwindow.ui</text></g>
  <g class="node orange"><rect x="166" y="48" width="90" height="34" rx="6"/><text class="mid" x="211" y="65">AUTOUIC</text></g>
  <g class="node plain"><rect x="290" y="48" width="134" height="34" rx="6"/><text class="mono mid" x="357" y="65">ui_mainwindow.h</text></g>

  <g class="node blue"><rect x="20" y="106" width="112" height="34" rx="6"/><text class="mono mid" x="76" y="123">Q_OBJECT (.h)</text></g>
  <g class="node orange"><rect x="166" y="106" width="90" height="34" rx="6"/><text class="mid" x="211" y="123">AUTOMOC</text></g>
  <g class="node plain"><rect x="290" y="106" width="134" height="34" rx="6"/><text class="mono mid" x="357" y="123">moc_*.cpp</text></g>

  <g class="node plain"><rect x="20" y="164" width="112" height="34" rx="6"/><text class="mono mid" x="76" y="181">main / .cpp</text></g>
  <g class="node teal"><rect x="290" y="164" width="134" height="34" rx="6"/><text class="mid" x="357" y="181">C++ 编译与链接</text></g>

  <path class="edge" d="M132 65 H162" marker-end="url(#arrow)"/>
  <path class="edge" d="M256 65 H286" marker-end="url(#arrow)"/>
  <path class="edge" d="M132 123 H162" marker-end="url(#arrow)"/>
  <path class="edge" d="M256 123 H286" marker-end="url(#arrow)"/>
  <path class="edge" d="M132 181 H286" marker-end="url(#arrow)"/>
  <path class="edge" d="M357 82 V102"/>
  <path class="edge" d="M357 140 V160" marker-end="url(#arrow)"/>

  <rect class="panel" x="460" y="0" width="244" height="224" rx="12"/>
  <text class="caps" x="478" y="26">RUNTIME (MAIN.CPP)</text>

  <g class="node blue"><rect x="476" y="48" width="212" height="34" rx="6"/><text class="mono mid" x="582" y="65">QApplication a(argc, argv)</text></g>
  <g class="node plain"><rect x="476" y="106" width="212" height="34" rx="6"/><text class="mono mid" x="582" y="123">MainWindow w; w.show();</text></g>
  <g class="node clay"><rect x="476" y="164" width="212" height="34" rx="17"/><text class="mono mid" x="582" y="181">QApplication::exec()</text></g>

  <path class="edge" d="M424 181 H472" marker-end="url(#arrow)"/>
  <path class="edge" d="M582 82 V102" marker-end="url(#arrow)"/>
  <path class="edge" d="M582 140 V160" marker-end="url(#arrow)"/>
</svg>
<svg viewBox="0 0 340 376">
  <rect class="panel" x="0" y="0" width="340" height="196" rx="12"/>
  <text class="caps" x="16" y="24">BUILD PIPELINE (CMAKE)</text>

  <g class="node violet"><rect x="16" y="40" width="94" height="32" rx="6"/><text class="mono mid" x="63" y="56">.ui 文件</text></g>
  <g class="node orange"><rect x="128" y="40" width="76" height="32" rx="6"/><text class="small mid" x="166" y="56">AUTOUIC</text></g>
  <g class="node plain"><rect x="222" y="40" width="102" height="32" rx="6"/><text class="mono mid" x="273" y="56">ui_*.h</text></g>

  <g class="node blue"><rect x="16" y="90" width="94" height="32" rx="6"/><text class="mono mid" x="63" y="106">Q_OBJECT</text></g>
  <g class="node orange"><rect x="128" y="90" width="76" height="32" rx="6"/><text class="small mid" x="166" y="106">AUTOMOC</text></g>
  <g class="node plain"><rect x="222" y="90" width="102" height="32" rx="6"/><text class="mono mid" x="273" y="106">moc_*.cpp</text></g>

  <g class="node teal"><rect x="16" y="144" width="308" height="34" rx="6"/><text class="mid" x="170" y="161">合入 main.cpp / .cpp 完成编译链接</text></g>

  <path class="edge" d="M110 56 H124" marker-end="url(#arrow)"/>
  <path class="edge" d="M204 56 H218" marker-end="url(#arrow)"/>
  <path class="edge" d="M110 106 H124" marker-end="url(#arrow)"/>
  <path class="edge" d="M204 106 H218" marker-end="url(#arrow)"/>
  <path class="edge" d="M273 122 V140" marker-end="url(#arrow)"/>

  <path class="edge" d="M170 196 V218" marker-end="url(#arrow)"/>

  <rect class="panel" x="0" y="222" width="340" height="154" rx="12"/>
  <text class="caps" x="16" y="246">RUNTIME (MAIN.CPP)</text>
  <g class="node blue"><rect x="16" y="260" width="308" height="30" rx="6"/><text class="mono mid" x="170" y="275">QApplication a(argc, argv)</text></g>
  <g class="node plain"><rect x="16" y="298" width="308" height="30" rx="6"/><text class="mono mid" x="170" y="313">MainWindow w; w.show();</text></g>
  <g class="node clay"><rect x="16" y="336" width="308" height="30" rx="15"/><text class="mono mid" x="170" y="351">QApplication::exec() 事件循环</text></g>
</svg>
```

进入运行期后，`main.cpp` 的职责非常清晰：

- `QApplication a(argc, argv)` 负责初始化整个桌面应用的底层资源与窗口系统连接，每个 Widgets 程序有且只能有一个实例。
- `MainWindow w; w.show();` 构造主窗口并发出绘制请求。
- `QApplication::exec()` 启动**事件循环**，让主线程停留在消息队列上，持续接收并派发鼠标点击、键盘输入、定时器与重绘事件，直到最后一个窗口关闭才返回退出码。

## 二、对象树、`centralwidget` 与信号槽绑定

理解了工程如何编译和启动之后，紧接着就会遇到开头的第一个疑问：为什么在 `MainWindow` 构造函数里用 `new` 创建了大量控件，析构函数里却不需要逐个 `delete`。

答案在于 Qt 的**对象树（Object Tree）内存管理机制**。只要一个 `QObject`（所有控件的基类）在构造时传入了父对象指针，它就会被登记到父对象的子对象列表中。当父对象被销毁时，Qt 会自动沿着树结构递归释放所有子对象。

与此同时，`QMainWindow` 内部已经预先划分好了菜单栏、工具栏、停靠区、状态栏和**中心部件（`centralwidget`）**。如果要往主窗口添加布局，必须把布局挂载到 `ui->centralwidget` 上，而不是直接给 `MainWindow` 本体设置布局。

```sketch title="QMainWindow 区域划分与对象树自动释放链" note="控件与布局应挂载在 centralwidget 下，避免与 QMainWindow 自带主布局冲突。"
<svg viewBox="0 0 704 236">
  <rect class="panel" x="0" y="0" width="320" height="236" rx="12"/>
  <text class="caps" x="20" y="26">QMAINWINDOW REGIONS</text>

  <rect class="window" x="20" y="42" width="280" height="174" rx="8"/>
  <g class="node plain"><rect x="34" y="54" width="252" height="26" rx="4"/><text class="small mid" x="160" y="67">menubar（菜单栏）</text></g>
  <g class="node teal"><rect x="34" y="88" width="252" height="86" rx="6"/><text class="b mid" x="160" y="114">centralwidget（中心部件）</text><text class="small mid" x="160" y="138">QVBoxLayout / 按钮 / 输入框挂在这里</text></g>
  <g class="node plain"><rect x="34" y="182" width="252" height="24" rx="4"/><text class="small mid" x="160" y="194">statusbar（状态栏）</text></g>

  <rect class="panel" x="344" y="0" width="360" height="236" rx="12"/>
  <text class="caps" x="364" y="26">OBJECT TREE OWNERSHIP</text>

  <g class="node blue"><rect x="444" y="44" width="160" height="32" rx="6"/><text class="mono mid" x="524" y="60">MainWindow w</text></g>
  <g class="node teal"><rect x="434" y="102" width="180" height="32" rx="6"/><text class="mono mid" x="524" y="118">ui-&gt;centralwidget</text></g>
  <g class="node plain"><rect x="360" y="164" width="96" height="32" rx="6"/><text class="mono mid" x="408" y="180">QLabel</text></g>
  <g class="node plain"><rect x="476" y="164" width="96" height="32" rx="6"/><text class="mono mid" x="524" y="180">QLineEdit</text></g>
  <g class="node plain"><rect x="592" y="164" width="96" height="32" rx="6"/><text class="mono mid" x="640" y="180">QPushButton</text></g>
  <text class="small mid" x="524" y="218">w 离开作用域析构时，递归 delete 全部子节点</text>

  <path class="edge" d="M524 76 V98" marker-end="url(#arrow)"/>
  <path class="edge" d="M524 134 V148 H408 V160" marker-end="url(#arrow)"/>
  <path class="edge" d="M524 134 V160" marker-end="url(#arrow)"/>
  <path class="edge" d="M524 134 V148 H640 V160" marker-end="url(#arrow)"/>
</svg>
<svg viewBox="0 0 340 374">
  <rect class="panel" x="0" y="0" width="340" height="176" rx="12"/>
  <text class="caps" x="16" y="24">QMAINWINDOW REGIONS</text>
  <g class="node plain"><rect x="16" y="38" width="308" height="26" rx="4"/><text class="small mid" x="170" y="51">menubar（菜单栏）</text></g>
  <g class="node teal"><rect x="16" y="72" width="308" height="60" rx="6"/><text class="b mid" x="170" y="94">centralwidget（中心部件）</text><text class="small mid" x="170" y="115">自定义布局与控件挂载区域</text></g>
  <g class="node plain"><rect x="16" y="140" width="308" height="24" rx="4"/><text class="small mid" x="170" y="152">statusbar（状态栏）</text></g>

  <rect class="panel" x="0" y="192" width="340" height="182" rx="12"/>
  <text class="caps" x="16" y="216">OBJECT TREE OWNERSHIP</text>
  <g class="node blue"><rect x="86" y="230" width="168" height="30" rx="6"/><text class="mono mid" x="170" y="245">MainWindow w</text></g>
  <g class="node teal"><rect x="86" y="276" width="168" height="30" rx="6"/><text class="mono mid" x="170" y="291">ui-&gt;centralwidget</text></g>
  <g class="node plain"><rect x="16" y="324" width="94" height="30" rx="6"/><text class="mono mid" x="63" y="339">QLabel</text></g>
  <g class="node plain"><rect x="123" y="324" width="94" height="30" rx="6"/><text class="mono mid" x="170" y="339">QLineEdit</text></g>
  <g class="node plain"><rect x="230" y="324" width="94" height="30" rx="6"/><text class="mono mid" x="277" y="339">QPushButton</text></g>
  <path class="edge" d="M170 260 V272" marker-end="url(#arrow)"/>
  <path class="edge" d="M170 306 V314 H63 V320" marker-end="url(#arrow)"/>
  <path class="edge" d="M170 306 V320" marker-end="url(#arrow)"/>
  <path class="edge" d="M170 306 V314 H277 V320" marker-end="url(#arrow)"/>
</svg>
```

控件放进窗口后，交互动作通过**信号与槽（Signal & Slot）**连接。Qt 5/6 推荐使用函数指针语法，由编译器在编译期检查信号和槽的签名是否匹配：

```cpp
// 连接成员槽函数
connect(m_button, &QPushButton::clicked, this, &MainWindow::onAddClicked);

// 简单逻辑也可以直接连接 Lambda，第三个参数 this 用于随接收者销毁自动断开连接
connect(m_button, &QPushButton::clicked, this, [this]() {
    ++m_count;
    m_label->setText(QString("点击次数：%1").arg(m_count));
});
```

在实际工程中，创建界面有“纯代码”和“`.ui` 拖拽”两条路径。两者并不冲突，关键在于事件绑定保持显式 `connect`：

- **纯代码方式**：适合动态增删控件或封装自定义组件，Git 差异审查清晰，但表单控件一多，排版代码会变长。
- **`.ui` 拖拽方式**：适合静态表单和复杂设置页，所见即所得。但即使界面用设计器画出来，事件绑定也建议回到 `.cpp` 里显式写 `connect(ui->addButton, ...)`，尽量少用设计器自动生成的 `on_<objectName>_clicked()`——后者依赖名字自动匹配，一旦重命名控件就会静默断链。

## 三、基础控件配置与 `QLCDNumber` 的 5 位截断机制

掌握了对象树与布局之后，再来看日常最常用的输入与展示控件。表单交互最常见的是单行输入框 `QLineEdit`，初始化后通常围绕占位提示、清空按钮、长度限制和回显模式四项进行配置：

```cpp
auto *passEdit = new QLineEdit(ui->centralwidget);
passEdit->setPlaceholderText("请输入密码");     // 灰色提示语，不计入 text()
passEdit->setClearButtonEnabled(true);          // 右侧一键清空按钮
passEdit->setEchoMode(QLineEdit::Password);     // 密码掩码显示
passEdit->setMaxLength(16);                     // 最大输入字符数

// 实时监听输入或回车提交
connect(passEdit, &QLineEdit::returnPressed, this, [passEdit]() {
    qDebug() << "提交内容：" << passEdit->text();
});
```

如果是纯数字输入，还可以配合 `QIntValidator` 在输入阶段直接拦截非法字符。

接着就能直接解释开头的第三个问题：**为什么把完整时间字符串传给 `QLCDNumber::display()`，屏幕上却只显示分和秒？**

原因在于 `QLCDNumber` 的属性 `digitCount` 默认值只有 **`5`**。当传入 `"MM-dd-yy HH:mm:ss"` 这类长达 17 个字符的字符串时，数码管无法容纳全部字符，会**默认保留最右侧的 5 个字符**——恰好就是 `"31:13"` 这一段分和秒。

```sketch title="QLCDNumber 默认 digitCount = 5 会从右侧截断长字符串" note="上：默认 5 位只保留最右侧 5 个字符；下：按字符串长度设为 17 位后完整显示。"
<svg viewBox="0 0 704 202">
  <rect class="panel" x="0" y="0" width="704" height="202" rx="12"/>
  <text class="caps" x="20" y="26">QLCDNUMBER DIGITCOUNT</text>

  <text class="small" x="20" y="64">默认 digitCount = 5</text>
  <g class="node clay"><rect x="156" y="44" width="234" height="36" rx="6"/><text class="mono mid" x="273" y="62">12-17-26 17:</text></g>
  <g class="node teal"><rect x="394" y="44" width="114" height="36" rx="6"/><text class="mono mid" x="451" y="62">31:13</text></g>
  <text class="small accent" x="524" y="56">左侧 12 位被截断</text>
  <text class="small" x="524" y="72">仅剩末尾 5 位分秒</text>

  <text class="small" x="20" y="138">setDigitCount(str.length())</text>
  <g class="node teal"><rect x="196" y="118" width="312" height="36" rx="6"/><text class="mono mid" x="352" y="136">12-17-26 17:31:13</text></g>
  <text class="small" x="524" y="138">共 17 位完整显示</text>

  <text class="small mute" x="20" y="182">注：QLCDNumber 仅支持数字、连字符、冒号、空格及少量七段码字符，不支持中文与斜杠。</text>
</svg>
<svg viewBox="0 0 340 232">
  <rect class="panel" x="0" y="0" width="340" height="232" rx="12"/>
  <text class="caps" x="16" y="24">QLCDNUMBER DIGITCOUNT</text>

  <text class="small" x="16" y="50">默认 digitCount = 5（左侧 12 位被截断）</text>
  <g class="node clay"><rect x="16" y="62" width="198" height="34" rx="6"/><text class="mono mid" x="115" y="79">12-17-26 17:</text></g>
  <g class="node teal"><rect x="218" y="62" width="106" height="34" rx="6"/><text class="mono mid" x="271" y="79">31:13</text></g>

  <text class="small" x="16" y="128">setDigitCount(str.length())（设为 17 位）</text>
  <g class="node teal"><rect x="16" y="140" width="308" height="34" rx="6"/><text class="mono mid" x="170" y="157">12-17-26 17:31:13</text></g>

  <text class="small mute" x="16" y="200">支持数字、-、:、空格；不支持中文与 /</text>
</svg>
```

解决方法只需在调用 `display()` 前同步位数，比在 `.ui` 里手数长度更不容易出错：

```cpp
QString timeText = QDateTime::currentDateTime().toString("yyyy-MM-dd HH:mm:ss");
ui->lcdNumber->setDigitCount(timeText.length());
ui->lcdNumber->display(timeText);
```

## 四、Linux 桌面下 `setWindowIcon()` 为何不显示图标

排查完控件自身属性，再回到第二个反差现象：图标文件存在，Qt 6 安装目录下的 `plugins/imageformats/libqico.so` 插件也齐全，为什么在 Ubuntu 桌面上运行程序时，调用 `this->setWindowIcon(icon)` 后界面上看不到任何变化？

这并不是代码写错，而是桌面平台差异叠加造成的两个事实：

- **GNOME 标题栏设计如此**：与 Windows 不同，Ubuntu 默认的 GNOME 窗口标题栏左上角本来就不绘制应用图标，应用图标只出现在左侧 Dock 栏和 `Alt+Tab` 切换列表里。
- **Wayland 协议的安全边界**：现代 Ubuntu 默认运行在 Wayland 会话（`XDG_SESSION_TYPE=wayland`）。Wayland 协议不允许应用程序在运行期直接通过 `setWindowIcon()` 把内存像素推给合成器当作任务栏图标；同理，顶层窗口主动调用 `this->move(0, 0)` 也会被 Wayland 合成器忽略。

```sketch title="setWindowIcon() 在 X11 (xcb) 与 Wayland 下的图标传递路径" note="开发期可切到 xcb 验证图标；Wayland 原生发布需提供 .desktop 文件并绑定 desktopFileName。"
<svg viewBox="0 0 704 228">
  <rect class="panel" x="0" y="0" width="340" height="228" rx="12"/>
  <text class="caps" x="20" y="26">X11 / XWAYLAND (QT_QPA_PLATFORM=xcb)</text>
  <g class="node blue"><rect x="20" y="46" width="300" height="34" rx="6"/><text class="mono mid" x="170" y="63">setWindowIcon(QIcon(...))</text></g>
  <g class="node plain"><rect x="20" y="104" width="300" height="34" rx="6"/><text class="small mid" x="170" y="121">写入 X11 窗口属性 _NET_WM_ICON</text></g>
  <g class="node teal"><rect x="20" y="162" width="300" height="38" rx="6"/><text class="mid" x="170" y="181">Dock 栏与 Alt+Tab 立即显示图标</text></g>
  <path class="edge" d="M170 80 V100" marker-end="url(#arrow)"/>
  <path class="edge" d="M170 138 V158" marker-end="url(#arrow)"/>

  <rect class="panel" x="364" y="0" width="340" height="228" rx="12"/>
  <text class="caps" x="384" y="26">WAYLAND NATIVE (UBUNTU GNOME)</text>
  <g class="node clay"><rect x="384" y="46" width="300" height="34" rx="6"/><text class="mono mid" x="534" y="63">setWindowIcon() 直接推送被忽略</text></g>
  <g class="node violet"><rect x="384" y="104" width="300" height="34" rx="6"/><text class="mono mid" x="534" y="121">setDesktopFileName("app-id")</text></g>
  <g class="node teal"><rect x="384" y="162" width="300" height="38" rx="6"/><text class="small mid" x="534" y="181">合成器读取 .desktop 的 Icon= 字段</text></g>
  <path class="edge hot" d="M534 80 V100" marker-end="url(#arrow)"/>
  <path class="edge" d="M534 138 V158" marker-end="url(#arrow)"/>
</svg>
<svg viewBox="0 0 340 412">
  <rect class="panel" x="0" y="0" width="340" height="196" rx="12"/>
  <text class="caps" x="16" y="24">X11 / XWAYLAND (XCB)</text>
  <g class="node blue"><rect x="16" y="40" width="308" height="32" rx="6"/><text class="mono mid" x="170" y="56">setWindowIcon(QIcon(...))</text></g>
  <g class="node plain"><rect x="16" y="90" width="308" height="32" rx="6"/><text class="small mid" x="170" y="106">写入 _NET_WM_ICON 属性</text></g>
  <g class="node teal"><rect x="16" y="140" width="308" height="34" rx="6"/><text class="small mid" x="170" y="157">Dock 栏与 Alt+Tab 立即生效</text></g>
  <path class="edge" d="M170 72 V86" marker-end="url(#arrow)"/>
  <path class="edge" d="M170 122 V136" marker-end="url(#arrow)"/>

  <rect class="panel" x="0" y="212" width="340" height="200" rx="12"/>
  <text class="caps" x="16" y="236">WAYLAND NATIVE (GNOME)</text>
  <g class="node clay"><rect x="16" y="252" width="308" height="32" rx="6"/><text class="small mid" x="170" y="268">setWindowIcon() 被协议忽略</text></g>
  <g class="node violet"><rect x="16" y="302" width="308" height="32" rx="6"/><text class="mono mid" x="170" y="318">setDesktopFileName("app-id")</text></g>
  <g class="node teal"><rect x="16" y="352" width="308" height="34" rx="6"/><text class="small mid" x="170" y="369">读取 .desktop 的 Icon= 显示</text></g>
  <path class="edge hot" d="M170 284 V298" marker-end="url(#arrow)"/>
  <path class="edge" d="M170 334 V348" marker-end="url(#arrow)"/>
</svg>
```

因此，在 Linux 上排查与处理图标可以按场景分两步走：

1. **验证图标资源本身可读**：先检查 `icon.isNull()`，或临时设给按钮 `button->setIcon(icon)`。控件内部图标由 Qt 自己绘制，不受 Wayland 约束。
2. **区分开发测试与正式发布**：开发期在运行环境中设置 `QT_QPA_PLATFORM=xcb`，即可立刻在 Dock 栏验证窗口图标；正式发布到 Wayland 桌面时，则在 `~/.local/share/applications/` 提供 `.desktop` 文件（优先使用 `.png` 或 `.svg`），并在 `main.cpp` 中调用 `QGuiApplication::setDesktopFileName(...)`。此外，工程路径应尽量通过 Qt 资源系统（`qt_add_resources`）打包，避免硬编码本机绝对路径。

## 五、Qt 6 常用基础工具类与日常自查清单

在把界面、控件和平台行为理顺后，业务逻辑里出现频率最高的就是字符串、时间与随机数三个基础工具类。尤其要注意从 Qt 5 迁移到 Qt 6 时的接口变化——很多旧教程里仍在使用的 `qrand()` 和 `qsrand()` 在 Qt 6 中已经被彻底移除，必须统一改用 `QRandomGenerator`。

```data title="Qt 6 入门阶段高频基础类与核心注意点" note="QRandomGenerator::global() 已自动完成安全播种，无需手动用当前时间初始化种子。"
组件或工具类 | 核心方法 | 常见误区与约束
QLineEdit | setPlaceholderText / setEchoMode / setMaxLength | 提示文本不计入 text()；纯数字输入配 QIntValidator
QLCDNumber | setDigitCount / display | 默认 digitCount 为 5，长字符串会被从右侧截断
QString | arg / split / toInt / toDouble / number | 占位符为 %1、%2，百分号必须写在数字前面
QDateTime | currentDateTime / toString("yyyy-MM-dd HH:mm:ss") | 大写 MM 为月份、小写 mm 为分钟、大写 HH 为 24 小时制
QRandomGenerator | global()->bounded(min, max) / generateDouble() | 区间左闭右开 [min, max)；Qt 6 已移除 qrand/qsrand
```

把这几个高频工具串成一段可直接验证的片段，就能覆盖大部分入门业务场景：

```cpp
// 1. QString 占位符拼接、拆分与数值互转
QString msg = QString("%1, %2, %3").arg(2026).arg("Qt6").arg(66.6);
QStringList parts = QString("12/17/2026").split("/");
int v1 = QString("123").toInt();
QString s1 = QString::number(345);

// 2. QDateTime 获取并格式化当前时间
QString now = QDateTime::currentDateTime().toString("yyyy-MM-dd HH:mm:ss");

// 3. QRandomGenerator 生成区间随机数（左闭右开）
int dice = QRandomGenerator::global()->bounded(1, 7);       // 1 ~ 6
double ratio = QRandomGenerator::global()->generateDouble(); // [0.0, 1.0)
```

回头对照文章开头那三个看似反直觉的现象，它们各自对应了 Qt 6 里的三条核心机制：

- 控件只 `new` 不 `delete` 却不泄漏，靠的是父对象指针建立起来的**对象树**。
- `QLCDNumber` 只显示分和秒，是因为没有显式覆盖默认的 **`digitCount = 5`**。
- Ubuntu 下 `setWindowIcon()` 没反应，是 **GNOME 标题栏设计 + Wayland 协议限制** 共同作用的结果。

每当写 Qt 桌面程序遇到画面与预期不符时，顺着“构建生成 → 对象树与布局 → 控件默认属性 → 平台抽象层”这四层依次排查，通常几分钟内就能定位到真正根因。
