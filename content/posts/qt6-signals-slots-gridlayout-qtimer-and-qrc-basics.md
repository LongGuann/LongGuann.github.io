---
title: "Qt 6 基础教学：常用控件、信号与槽、栅格布局、定时器与资源文件轮播"
description: "面向 Qt 6 Widgets 初学者的基础入门教程：按角色梳理 11 个常用控件，演示单控件与多按钮的信号槽绑定、QGridLayout 栅格排版与防拉伸控制、QTimer 定时驱动及 .qrc 资源文件配置，最后串成 1 秒图片轮播完整实现。"
date: 2026-12-19
tag: "Qt"
tags:
  - "Qt"
  - "C++"
  - "Widgets"
  - "CMake"
---

刚学会在 Qt 6 窗口里摆出按钮、标签和输入框之后，很快会遇到四个最常见的基础问题：

- 控件摆在界面上之后，点击按钮或输入文字该如何触发对应的逻辑，多个按钮能否共用同一个槽函数。
- 用 `setGeometry()` 手写坐标虽然直观，但窗口一旦拉伸，控件要么原地不动，要么跟着整行拉宽变形。
- 想要每隔 1 秒自动执行一次更新操作，靠循环等待会把界面卡死，正确的定时机制应该怎么写。
- 图片用本地绝对路径能显示，但换一台电脑就找不到文件，改用 `.qrc` 资源文件后，在 CMake 工程里却经常一片空白。

这四个问题刚好对应 Qt Widgets 入门阶段的四块核心积木：**控件选型与交互（信号与槽）、自动排版（栅格布局）、时间驱动（定时器）以及资源打包（`.qrc` 与 `QPixmap`）**。把这四块基础搭稳，就能写出一个可交互、会自适应窗口、带定时和图片展示的桌面小界面。

本文严格围绕这四块基础知识展开，按五步逐步推进：

1. **基础控件按角色分类**：把 11 个常用基础控件分成四组记忆，理清易混控件的选型边界。
2. **信号与槽基础写法**：掌握单控件监听、密码显示/隐藏切换，以及多按钮共用一个槽函数的三种写法。
3. **栅格布局 `QGridLayout`**：掌握 `QMainWindow` 的布局挂接点、冲突排查，以及防止按钮随窗口拉伸的方法。
4. **定时器 `QTimer` 与 `.qrc` 资源文件**：掌握周期定时与暂停控制、CMake 下的资源编译开关以及基础 QSS 样式。
5. **综合实例**：把前面的知识点合在一起，实现一个每隔 1 秒自动切换图片的标签轮播功能。

## 一、基础控件按角色分类与选型

Qt Widgets 提供了大量控件，初学者如果按名称逐个死记，很容易把用途搞混。按界面承担的职责，可以把入门阶段最常用的 11 个控件归成四组：交互输入、选择操作、展示与状态、页面容器。

```data title="Qt 6 常用基础控件速查表" note="按交互角色分组，列出日常开发中最先用到的高频信号与成员函数。"
控件 | 所属角色 | 核心用途 | 高频信号或方法
QPushButton | 交互输入 | 触发点击或开关操作 | clicked()、toggled(bool)、setText()
QLabel | 展示与状态 | 显示文字或图片 | setText()、setPixmap()、setStyleSheet()
QLineEdit | 交互输入 | 单行文本与密码输入 | textChanged()、returnPressed()、setEchoMode()
QComboBox | 选择操作 | 下拉列表单选 | currentIndexChanged、addItems()、currentText()
QCheckBox | 选择操作 | 勾选复选框 | checkStateChanged、toggled(bool)、isChecked()
QSpinBox | 选择操作 | 带范围与前后缀的数字调节 | valueChanged、setRange()、setPrefix()、setSuffix()
QTextEdit | 展示与状态 | 多行文本显示与编辑 | append()、setPlainText()、moveCursor()
QTableWidget | 展示与状态 | 表格列表展示 | setRowCount()、setColumnCount()、setHorizontalHeaderLabels()、setItem()
QStatusBar | 展示与状态 | 窗口底部临时提示 | showMessage(text, timeout)
QGroupBox | 页面容器 | 带标题和边框的逻辑分组 | 内部配合水平或垂直布局整理控件
QStackedWidget | 页面容器 | 多子页面层叠切换 | setCurrentIndex(int)
```

在初学阶段，有两组控件最容易选错，提前分清楚可以少走很多弯路：

- **多页面切换选 `QStackedWidget`，不要选 `QComboBox`**。`QComboBox` 是下拉选择框，`addItems()` 只是往菜单里添加选项文字，本身不能装载页面。`QStackedWidget` 才是真正存放多个子页面的栈容器，调用 `setCurrentIndex(index)` 即可切换当前显示的页面。实际界面里，常把左侧按钮或 `QComboBox` 当作“遥控器”，再去驱动 `QStackedWidget` 切页。
- **限定范围的数值输入选 `QSpinBox`，不要硬用 `QLineEdit`**。例如需要输入 0 到 999 的价格且前面带 `￥` 符号，用 `QLineEdit` 还得手动校验非法字符并截取前缀。改用 `QSpinBox` 后，调用 `setRange(0, 999)` 和 `setPrefix("￥")` 即可同时完成范围限制、前后缀显示和纯整数读取。

另外在 Qt 6 编码时，还有三个细节值得顺手记牢：

- **`QCheckBox` 信号**：旧资料常写 `stateChanged(int)`，但在较新的 Qt 6 版本（6.7 及以上）中已标记废弃，推荐改用 `&QCheckBox::checkStateChanged`；如果只需要普通的勾选/取消二态，直接用 `&QCheckBox::toggled`（参数为 `bool`）更简洁。
- **属性与函数拼写**：`QSpinBox` 的前缀属性拼写是 `prefix`（单个 `f`），后缀是 `suffix`；设置样式表的函数名采用驼峰命名 `setStyleSheet()`，注意 `S` 大写。
- **表格项内存**：调用 `table->setItem(row, col, new QTableWidgetItem("内容"))` 后，表格会接管该条目对象的生命周期，不需要手动 `delete`。

## 二、信号与槽：单控件绑定与多按钮复用

认识完常用控件，下一步就是让控件“动起来”。在 Qt 6 中，界面交互通过**信号（Signal）与槽（Slot）**完成：当控件发生某种事件（例如按钮被点击、输入框内容变化）时发射信号，连接到该信号的槽函数就会自动执行。

### 1. Qt 6 推荐的连接写法

Qt 6 推荐使用**函数指针语法**进行连接，基本形式如下：

```cpp
connect(信号发送者, &发送者类::信号名, 信号接收者, 槽函数或Lambda);
```

相比早期使用 `SIGNAL()`、`SLOT()` 宏的字符串写法，函数指针写法会在编译阶段检查拼写和参数类型，出错立刻提示，不必等到运行时才发现连接没生效。同时，在 Qt 6 中，使用新式连接时，普通成员函数和 Lambda 表达式都可以直接作为槽来响应信号；只有需要被元对象系统按名称反射调用，或供 QML、UI 设计师自动按名连接时，才必须将函数声明在 `slots:` 区域内。

### 2. 基础实例：输入框监听与密码显示切换

先看最常见的两个单控件练习：实时监听用户名输入，以及点击按钮循环切换密码明文与密文。

```cpp
// 1. 单行输入框：文本每次变化都触发成员函数槽
connect(UserName, &QLineEdit::textChanged, this, &MainWindow::onTextChanged);

// 2. 密码框默认设为密文模式
PassWd->setEchoMode(QLineEdit::Password);

// 3. 点击按钮循环切换显示与隐藏
void MainWindow::onClicked()
{
    if (PassWd->echoMode() == QLineEdit::Password) {
        PassWd->setEchoMode(QLineEdit::Normal);
        dis_and_hide->setText("隐藏");
    } else {
        PassWd->setEchoMode(QLineEdit::Password);
        dis_and_hide->setText("显示");
    }
}
```

这里直接通过 `PassWd->echoMode()` 读取当前模式做 `if / else` 切换，不需要额外维护一个布尔标志位，能保证输入框状态和按钮文字始终同步。

### 3. 多个按钮共用同一个槽函数

当界面上有多个按钮（例如一个控制密码显隐，另一个控制定时器暂停/继续，或一组页面导航按钮）时，不必为每个按钮都单独写一个槽函数。Qt 中有三种常用的多对一绑定方式：

- **方式一：直接绑定同一个槽，槽内用 `sender()` 区分**。在槽函数中调用 `qobject_cast<QPushButton *>(sender())` 获取触发信号的按钮指针，再根据指针或 `text()` 分支处理。
- **方式二：用 Lambda 给同一个带参槽传入编号（Qt 6 推荐）**。写一个接收 `int` 编号的统一槽函数，连接不同按钮时在 Lambda 里传入对应编号。这种方式类型安全，不用在槽函数里做指针转换。
- **方式三：用 `QButtonGroup` 按钮组管理**。把一批同类按钮加入 `QButtonGroup` 并分配 `id`，只需连接一次 `idClicked(int)` 信号即可统一分发，适合导航栏或计算器键盘等按钮较多的场景。

```sketch title="多按钮绑定同一个槽函数的两种常用分发路径" note="方式二适合 2 到 3 个按钮；按钮较多时改用 QButtonGroup 只需 connect 一次。"
<svg viewBox="0 0 704 206">
  <rect class="panel" x="0" y="0" width="340" height="206" rx="12"/>
  <text class="caps" x="20" y="26">LAMBDA 传参分发</text>
  <g class="node plain"><rect x="16" y="50" width="114" height="34" rx="4"/><text class="mid" x="73" y="67">dis_and_hide</text></g>
  <g class="node plain"><rect x="16" y="114" width="114" height="34" rx="4"/><text class="mid" x="73" y="131">timerBtn</text></g>
  <g class="node blue"><rect x="156" y="50" width="72" height="34" rx="4"/><text class="mid" x="192" y="67">传参 1</text></g>
  <g class="node blue"><rect x="156" y="114" width="72" height="34" rx="4"/><text class="mid" x="192" y="131">传参 2</text></g>
  <g class="node teal"><rect x="252" y="82" width="72" height="34" rx="4"/><text class="mid" x="288" y="99">统一槽</text></g>
  <path class="edge" d="M130 67 H152" marker-end="url(#arrow)"/>
  <path class="edge" d="M130 131 H152" marker-end="url(#arrow)"/>
  <path class="edge" d="M228 67 H240 V92 H248" marker-end="url(#arrow)"/>
  <path class="edge" d="M228 131 H240 V106 H248" marker-end="url(#arrow)"/>
  <text class="small mute" x="20" y="182">按编号进入不同 if 分支</text>

  <rect class="panel" x="364" y="0" width="340" height="206" rx="12"/>
  <text class="caps" x="384" y="26">QBUTTONGROUP 按钮组</text>
  <g class="node plain"><rect x="384" y="46" width="68" height="30" rx="4"/><text class="mid" x="418" y="61">btn1</text></g>
  <g class="node plain"><rect x="384" y="88" width="68" height="30" rx="4"/><text class="mid" x="418" y="103">btn2</text></g>
  <g class="node plain"><rect x="384" y="130" width="68" height="30" rx="4"/><text class="mid" x="418" y="145">btn3</text></g>
  <g class="node orange"><rect x="484" y="74" width="104" height="54" rx="4"/><text class="mid" x="536" y="94">ButtonGroup</text><text class="small mid" x="536" y="114">id: 0 / 1 / 2</text></g>
  <g class="node teal"><rect x="614" y="84" width="74" height="34" rx="4"/><text class="mid" x="651" y="101">统一槽</text></g>
  <path class="edge" d="M452 61 H468 V88 H480" marker-end="url(#arrow)"/>
  <path class="edge" d="M452 103 H480" marker-end="url(#arrow)"/>
  <path class="edge" d="M452 145 H468 V114 H480" marker-end="url(#arrow)"/>
  <path class="edge" d="M588 101 H610" marker-end="url(#arrow)"/>
  <text class="small mute" x="384" y="182">只 connect 一次 idClicked(int)</text>
</svg>
<svg viewBox="0 0 340 376">
  <rect class="panel" x="0" y="0" width="340" height="176" rx="12"/>
  <text class="caps" x="16" y="24">LAMBDA 传参分发</text>
  <g class="node plain"><rect x="14" y="44" width="114" height="34" rx="4"/><text class="mid" x="71" y="61">dis_and_hide</text></g>
  <g class="node plain"><rect x="14" y="100" width="114" height="34" rx="4"/><text class="mid" x="71" y="117">timerBtn</text></g>
  <g class="node blue"><rect x="152" y="44" width="70" height="34" rx="4"/><text class="mid" x="187" y="61">传参 1</text></g>
  <g class="node blue"><rect x="152" y="100" width="70" height="34" rx="4"/><text class="mid" x="187" y="117">传参 2</text></g>
  <g class="node teal"><rect x="248" y="72" width="78" height="34" rx="4"/><text class="mid" x="287" y="89">统一槽</text></g>
  <path class="edge" d="M128 61 H148" marker-end="url(#arrow)"/>
  <path class="edge" d="M128 117 H148" marker-end="url(#arrow)"/>
  <path class="edge" d="M222 61 H235 V82 H244" marker-end="url(#arrow)"/>
  <path class="edge" d="M222 117 H235 V96 H244" marker-end="url(#arrow)"/>
  <text class="small mute" x="16" y="158">按编号进入不同 if 分支</text>

  <rect class="panel" x="0" y="192" width="340" height="184" rx="12"/>
  <text class="caps" x="16" y="216">QBUTTONGROUP 按钮组</text>
  <g class="node plain"><rect x="16" y="236" width="64" height="30" rx="4"/><text class="mid" x="48" y="251">btn1</text></g>
  <g class="node plain"><rect x="16" y="276" width="64" height="30" rx="4"/><text class="mid" x="48" y="291">btn2</text></g>
  <g class="node plain"><rect x="16" y="316" width="64" height="30" rx="4"/><text class="mid" x="48" y="331">btn3</text></g>
  <g class="node orange"><rect x="110" y="264" width="106" height="54" rx="4"/><text class="mid" x="163" y="284">ButtonGroup</text><text class="small mid" x="163" y="304">id: 0 / 1 / 2</text></g>
  <g class="node teal"><rect x="242" y="274" width="82" height="34" rx="4"/><text class="mid" x="283" y="291">统一槽</text></g>
  <path class="edge" d="M80 251 H95 V278 H106" marker-end="url(#arrow)"/>
  <path class="edge" d="M80 291 H106" marker-end="url(#arrow)"/>
  <path class="edge" d="M80 331 H95 V304 H106" marker-end="url(#arrow)"/>
  <path class="edge" d="M216 291 H238" marker-end="url(#arrow)"/>
  <text class="small mute" x="16" y="362">只 connect 一次 idClicked(int)</text>
</svg>
```

采用 Lambda 传参时，只需写一个接收编号的槽函数 `onSwitchPage(int pageIndex)`，连接代码非常简洁：

```cpp
connect(dis_and_hide, &QPushButton::clicked, this, [this]() { onSwitchPage(1); });
connect(timerBtn,     &QPushButton::clicked, this, [this]() { onSwitchPage(2); });
```

写多按钮连接时有两个高频失误需要留意：

1. **先 `new` 再 `connect`**：如果成员变量指针还没执行 `new QPushButton(this)` 就先调用了 `connect()`，传入的是未初始化的野指针，编译虽然可能通过，但程序一启动就会闪退。
2. **头文件不要漏声明类**：在 `mainwindow.h` 中新增 `QTimer *timer;` 等成员指针时，要在头文件顶部加上前置声明 `class QTimer;`（或 `#include <QTimer>`），否则编译阶段会报错。

## 三、栅格布局 `QGridLayout` 与防拉伸控制

理顺信号与槽后，下一个立刻会碰到的问题就是排版。手写 `setGeometry()` 虽然上手快，但只要拖大或缩小窗口，控件位置不会跟着调整，窗口略微偏小还会把边缘控件裁掉。使用布局管理器（如 `QGridLayout` 栅格布局）可以把控件按行和列排好，并随窗口尺寸自动缩放。

### 1. 创建栅格布局的标准步骤

在 `QMainWindow` 中使用代码创建栅格布局，最容易出错的一步是选错父对象。`QMainWindow` 自身已经预留了菜单栏、工具栏和状态栏的固定框架，不能直接写 `new QGridLayout(this)`，而必须绑定到中心部件 `ui->centralwidget` 上（如果是普通的 `QWidget` 窗口，则可以直接绑到 `this`）。

```cpp
// 1. 创建栅格布局并绑定到 centralwidget
QGridLayout *grid = new QGridLayout(ui->centralwidget);

// 2. 按 (控件, 行, 列) 或 (控件, 行, 列, 跨行数, 跨列数) 放入控件
grid->addWidget(Title,        0, 0, 1, 2); // 第 0 行，横向跨 2 列
grid->addWidget(UserName,     1, 0, 1, 2); // 第 1 行，横向跨 2 列
grid->addWidget(PassWd,       2, 0);       // 第 2 行第 0 列
grid->addWidget(dis_and_hide, 2, 1);       // 第 2 行第 1 列
grid->addWidget(Login,        3, 0);       // 第 3 行第 0 列
grid->addWidget(Register,     3, 1);       // 第 3 行第 1 列
grid->addWidget(timerBtn,     4, 0, 1, 2); // 第 4 行，横向跨 2 列
grid->addWidget(imgLabel,     5, 0, 1, 2, Qt::AlignCenter); // 第 5 行居中
```

一旦控件交给了 `QGridLayout`，就不要再对它们调用 `setGeometry()`，同时应把界面上所有需要排版的控件统一加入布局，避免手写坐标的控件和布局内的控件互相遮挡。

```sketch title="QMainWindow 中心区域的 6 行 2 列栅格排版结构" note="跨列参数为 2 的控件铺满整行，未跨列的控件左右并排。"
<svg viewBox="0 0 704 280">
  <rect class="panel" x="0" y="0" width="704" height="280" rx="12"/>
  <text class="caps" x="24" y="28">QGRIDLAYOUT ON CENTRALWIDGET (6 ROWS x 2 COLS)</text>
  <rect class="window" x="24" y="42" width="656" height="216" rx="8"/>

  <text class="small mute" x="38" y="67">Row 0</text>
  <g class="node blue"><rect x="92" y="50" width="568" height="28" rx="4"/><text class="mid" x="376" y="64">Title（跨 2 列）</text></g>

  <text class="small mute" x="38" y="101">Row 1</text>
  <g class="node plain"><rect x="92" y="84" width="568" height="28" rx="4"/><text class="mid" x="376" y="98">UserName（跨 2 列）</text></g>

  <text class="small mute" x="38" y="135">Row 2</text>
  <g class="node plain"><rect x="92" y="118" width="416" height="28" rx="4"/><text class="mid" x="300" y="132">PassWd（Col 0）</text></g>
  <g class="node orange"><rect x="520" y="118" width="140" height="28" rx="4"/><text class="mid" x="590" y="132">dis_and_hide</text></g>

  <text class="small mute" x="38" y="169">Row 3</text>
  <g class="node plain"><rect x="92" y="152" width="278" height="28" rx="4"/><text class="mid" x="231" y="166">Login（Col 0）</text></g>
  <g class="node plain"><rect x="382" y="152" width="278" height="28" rx="4"/><text class="mid" x="521" y="166">Register（Col 1）</text></g>

  <text class="small mute" x="38" y="203">Row 4</text>
  <g class="node orange"><rect x="92" y="186" width="568" height="28" rx="4"/><text class="mid" x="376" y="200">timerBtn：暂停 / 继续（跨 2 列）</text></g>

  <text class="small mute" x="38" y="237">Row 5</text>
  <g class="node teal"><rect x="256" y="220" width="240" height="28" rx="4"/><text class="mid" x="376" y="234">imgLabel（AlignCenter）</text></g>
</svg>
<svg viewBox="0 0 340 272">
  <rect class="panel" x="0" y="0" width="340" height="272" rx="12"/>
  <text class="caps" x="16" y="24">QGRIDLAYOUT (6 ROWS x 2 COLS)</text>
  <rect class="window" x="16" y="36" width="308" height="220" rx="8"/>

  <g class="node blue"><rect x="28" y="46" width="284" height="28" rx="4"/><text class="mid" x="170" y="60">Row 0：Title（跨 2 列）</text></g>
  <g class="node plain"><rect x="28" y="80" width="284" height="28" rx="4"/><text class="mid" x="170" y="94">Row 1：UserName（跨 2 列）</text></g>
  <g class="node plain"><rect x="28" y="114" width="176" height="28" rx="4"/><text class="mid" x="116" y="128">Row 2：PassWd</text></g>
  <g class="node orange"><rect x="212" y="114" width="100" height="28" rx="4"/><text class="mid" x="262" y="128">显示/隐藏</text></g>
  <g class="node plain"><rect x="28" y="148" width="138" height="28" rx="4"/><text class="mid" x="97" y="162">Row 3：Login</text></g>
  <g class="node plain"><rect x="174" y="148" width="138" height="28" rx="4"/><text class="mid" x="243" y="162">Register</text></g>
  <g class="node orange"><rect x="28" y="182" width="284" height="28" rx="4"/><text class="mid" x="170" y="196">Row 4：timerBtn（跨 2 列）</text></g>
  <g class="node teal"><rect x="74" y="216" width="192" height="28" rx="4"/><text class="mid" x="170" y="230">Row 5：imgLabel 居中</text></g>
</svg>
```

### 2. 常见排查：写好了栅格布局却没有生效

如果在代码中写好了 `new QGridLayout(ui->centralwidget)`，运行后布局却完全没有生效，控制台通常会出现一条提示：`Attempting to add QLayout "" to QWidget "centralwidget", which already has a layout`。

原因是 Qt 规定**同一个容器控件只能拥有一个顶层布局**。如果在 `.ui` 设计师中曾经给 `centralwidget` 点过栅格布局，`ui->setupUi(this)` 执行时就已经为它装上了布局，代码里再新建的布局会被直接忽略。解决方式二选一：

- 在 Qt Designer 中选中 `centralwidget` 点击**打破布局**（或删掉 `.ui` 中 `centralwidget` 下的 `<layout .../>` 节点），由代码全权管理布局。
- 或者不再手动 `new QGridLayout`，直接往 `.ui` 生成好的布局对象（例如 `ui->gridLayout`）里调用 `addWidget()`。

### 3. 窗口拉伸时，如何不让按钮跟着被拉宽

放进栅格布局后，`QPushButton` 默认的水平大小策略允许它跟着单元格拉宽。如果希望 `Login` 按钮在窗口拉大时保持原尺寸不变，有三种常用方法：

- **固定像素尺寸**：调用 `Login->setFixedSize(80, 40)` 或 `Login->setFixedWidth(80)`，宽高锁死。
- **在 `addWidget` 时指定对齐方式**：写成 `grid->addWidget(Login, 3, 0, Qt::AlignCenter)`。只要传入对齐标志，布局就会按按钮自身的推荐尺寸显示，不再强行拉满单元格。
- **修改大小策略**：调用 `Login->setSizePolicy(QSizePolicy::Fixed, QSizePolicy::Fixed)`，让按钮根据自身文字决定大小且不随父容器拉伸。

## 四、定时器 `QTimer` 与 `.qrc` 资源文件配置

界面能响应点击、能整齐排版之后，要让界面“自己按节奏变化”并显示内置图片，还需要掌握定时器 `QTimer` 和 Qt 资源系统 `.qrc`。

### 1. 定时器 `QTimer` 的基本用法

可以把 `QTimer` 理解成一个闹钟：设好时间间隔后启动，每到点就发射一次 `timeout()` 信号，从而触发绑定的槽函数。日常只需要记住 1 个信号和 3 个方法：

- **信号**：`&QTimer::timeout`（每次超时触发）。
- **方法**：`start(int msec)` 启动并设置毫秒间隔、`stop()` 停止、`setInterval(int msec)` 单独修改间隔。

如果需要在别的按钮槽函数里暂停或继续定时器，应把 `QTimer *timer` 声明为类的成员变量，然后配合 `isActive()` 判断当前运行状态：

```cpp
// 启动每 1 秒触发一次的周期定时器（注意单位是毫秒）
timer = new QTimer(this);
connect(timer, &QTimer::timeout, this, [this]() {
    qDebug() << "定时 1s";
});
timer->start(1000);

// 如果只需要延迟执行一次，使用静态方法一行即可
QTimer::singleShot(2000, this, []() {
    qDebug() << "2 秒后仅执行一次";
});
```

在「暂停 / 继续」按钮的槽函数中，只需要像切换密码模式一样判断 `timer->isActive()`：

```cpp
if (timer->isActive()) {
    timer->stop();
    timerBtn->setText("继续");
} else {
    timer->start(); // 沿用此前设好的 1000ms 间隔继续运行
    timerBtn->setText("暂停");
}
```

### 2. `.qrc` 资源文件与 CMake 必查配置

如果在代码里直接写硬盘绝对路径加载图片，程序复制到别的机器就会失效。Qt 提供 XML 格式的 `.qrc` 资源文件，在编译阶段通过 `rcc` 工具将图片直接打包进可执行程序内部。

在 Qt Creator 中添加资源文件按四步完成：

1. 在左侧项目树右键工程名，选择**添加新文件**。
2. 左侧选 **Qt**，右侧选 **Qt Resource File**，填入资源文件名（如 `pic`）完成创建。
3. 打开 `pic.qrc`，**必须先点击「添加前缀」**（例如设为 `/img`），旁边的「添加文件」按钮才会变为可用状态。
4. 点击**添加文件**选中工程目录中的图片文件（例如 `img/1.jpeg`、`img/2.jpeg`、`img/3.jpeg`），并保存。

在 Qt 6 的 CMake 工程中，添加完 `.qrc` 后如果图片没有显示，需要重点核对 `CMakeLists.txt` 中的两处配置：开启自动资源编译开关，并将 `pic.qrc` 加入构建目标的源文件列表。

```cmake
set(CMAKE_AUTORCC ON)
set_target_properties(Learn PROPERTIES AUTORCC ON)

target_sources(Learn
    PRIVATE
        pic.qrc
)
```

资源路径的写法规则是**冒号 + 前缀 + 文件相对路径**。举个容易忽略的例子：如果 `pic.qrc` 中的前缀是 `/img`，而文件本身放在工程的 `img/` 子目录下：

```xml
<RCC>
    <qresource prefix="/img">
        <file>img/1.jpeg</file>
        <file>img/2.jpeg</file>
        <file>img/3.jpeg</file>
    </qresource>
</RCC>
```

那么代码里对应的完整路径是 `":/img/img/1.jpeg"`，而不是 `":/img/1.jpeg"`。最不容易拼错的方法，是在 Qt Creator 左侧资源树中直接右键图片，选择**复制路径**粘贴到代码里。

```sketch title="Qt 6 CMake 工程中资源图片从磁盘到界面的加载链路" note="CMake 开启 AUTORCC 后，rcc 会把 pic.qrc 里的图片编进程序，运行时用冒号路径读取。"
<svg viewBox="0 0 704 168">
  <rect class="panel" x="0" y="0" width="704" height="168" rx="12"/>
  <text class="caps" x="24" y="28">QRC RESOURCE PIPELINE (QT 6 + CMAKE)</text>

  <g class="node plain"><rect x="24" y="54" width="126" height="48" rx="4"/><text class="mid" x="87" y="72">pic.qrc</text><text class="small mid" x="87" y="90">prefix="/img"</text></g>
  <g class="node orange"><rect x="184" y="54" width="142" height="48" rx="4"/><text class="mid" x="255" y="72">CMake AUTORCC</text><text class="small mid" x="255" y="90">rcc 编译进程序</text></g>
  <g class="node blue"><rect x="360" y="54" width="150" height="48" rx="4"/><text class="mid" x="435" y="72">QPixmap</text><text class="small mid" x="435" y="90">":/img/img/1.jpeg"</text></g>
  <g class="node teal"><rect x="544" y="54" width="136" height="48" rx="4"/><text class="mid" x="612" y="72">QLabel</text><text class="small mid" x="612" y="90">setPixmap()</text></g>

  <path class="edge" d="M150 78 H180" marker-end="url(#arrow)"/>
  <path class="edge" d="M326 78 H356" marker-end="url(#arrow)"/>
  <path class="edge" d="M510 78 H540" marker-end="url(#arrow)"/>

  <text class="small mute" x="24" y="140">若图片显示空白：优先检查 CMakeLists.txt 的 AUTORCC 开关，以及路径前缀是否漏写或重复。</text>
</svg>
<svg viewBox="0 0 340 318">
  <rect class="panel" x="0" y="0" width="340" height="318" rx="12"/>
  <text class="caps" x="16" y="24">QRC RESOURCE PIPELINE</text>

  <g class="node plain"><rect x="36" y="42" width="268" height="44" rx="4"/><text class="mid" x="170" y="58">pic.qrc</text><text class="small mid" x="170" y="76">prefix="/img" + img/1.jpeg</text></g>
  <g class="node orange"><rect x="36" y="106" width="268" height="44" rx="4"/><text class="mid" x="170" y="122">CMake AUTORCC</text><text class="small mid" x="170" y="140">rcc 将图片打包进可执行文件</text></g>
  <g class="node blue"><rect x="36" y="170" width="268" height="44" rx="4"/><text class="mid" x="170" y="186">QPixmap(":/img/img/1.jpeg")</text><text class="small mid" x="170" y="204">按冒号开头的虚拟路径加载</text></g>
  <g class="node teal"><rect x="36" y="234" width="268" height="44" rx="4"/><text class="mid" x="170" y="250">imgLabel-&gt;setPixmap(pix)</text><text class="small mid" x="170" y="268">配合 setScaledContents(true)</text></g>

  <path class="edge" d="M170 86 V102" marker-end="url(#arrow)"/>
  <path class="edge" d="M170 150 V166" marker-end="url(#arrow)"/>
  <path class="edge" d="M170 214 V230" marker-end="url(#arrow)"/>

  <text class="small mute" x="16" y="302">空白时检查 AUTORCC 与资源路径前缀</text>
</svg>
```

### 3. 基础 QSS 样式写法

除了给 `QLabel` 贴图，也可以通过 UI 设计师（右键控件选择**改变样式表**）或代码中的 `setStyleSheet()` 美化控件外观。入门阶段掌握以下几条最常用的 QSS 规则即可：

```cpp
// 使用资源路径给按钮铺满背景图（border-image 会自动缩放铺满控件）
ui->pushButton->setStyleSheet("border-image: url(:/img/img/1.jpeg);");

// 常见基础样式组合
label->setStyleSheet(
    "color: #ffffff;"            // 前景色（文字颜色）
    "background-color: #333333;" // 背景色
    "border: 1px solid #666;"    // 1 像素实线边框（去掉边框写 border: none;）
    "border-radius: 4px;"        // 圆角半径
);
```

在样式表里添加图片资源时有三个选项：`border-image` 会自动拉伸填满控件，日常用得最多；`background-image` 默认平铺重复且不缩放；`image` 则保持原比例显示，不会拉满整个区域。

## 五、综合实例：1 秒自动轮播图片

现在把前面四节的知识点串起来，实现一个完整的入门小功能：**使用定时器，每隔 1 秒在 `QLabel` 上循环切换显示 `.qrc` 中的三张图片，并支持通过按钮暂停或继续轮播**。

### 1. 头文件成员声明

在 `mainwindow.h` 中准备图片标签指针、图片路径列表以及当前播放下标：

```cpp
#include <QMainWindow>
#include <QStringList>

class QLabel;
class QPushButton;
class QTimer;

// MainWindow 的 private 成员中新增：
QLabel *imgLabel;
QStringList imgList;
int imgIndex = 0;
QTimer *timer;
```

### 2. 初始化图片列表与轮播标签

在 `mainwindow.cpp` 的构造函数中，将资源路径存入 `imgList`，创建 `imgLabel` 并设置固定画框尺寸与自动缩放，最后放入栅格布局中。

```cpp
#include <QPixmap>

// 1. 准备资源图片路径列表
imgList = {
    ":/img/img/1.jpeg",
    ":/img/img/2.jpeg",
    ":/img/img/3.jpeg"
};

// 2. 创建标签并先显示第 1 张图
imgLabel = new QLabel(this);
imgLabel->setFixedSize(240, 460);
imgLabel->setScaledContents(true); // 让图片自动缩放贴合标签大小
imgLabel->setPixmap(QPixmap(imgList[0]));
grid->addWidget(imgLabel, 5, 0, 1, 2, Qt::AlignCenter);
```

`setScaledContents(true)` 是初学者很容易漏写的一行。如果不加这句，高分辨率原图放进较小的 `QLabel` 里时，只会露出原图的左上角区域，看起来像图片被裁切了。

### 3. 连接定时器实现循环切图

直接复用前面已经启动的 1 秒定时器 `timer`，把 `timeout` 信号连接到切图逻辑上。每次超时时，用取余运算 `%` 让下标在 `0 -> 1 -> 2 -> 0` 之间循环，再通过 `QPixmap` 加载对应图片更新到标签上：

```cpp
connect(timer, &QTimer::timeout, this, [this]() {
    imgIndex = (imgIndex + 1) % imgList.size();
    QPixmap pix(imgList[imgIndex]);
    if (pix.isNull()) {
        qDebug() << "图片加载失败，请检查资源路径与 AUTORCC:" << imgList[imgIndex];
        return;
    }
    imgLabel->setPixmap(pix);
});
```

因为轮播复用了同一个 `timer`，前面写好的「暂停 / 继续」按钮无需任何改动，点击时就可以直接控制图片轮播的暂停与恢复。若运行后标签空白，保留 `pix.isNull()` 日志输出就能第一时间判断是路径拼写有误，还是 `CMakeLists.txt` 漏开了 `AUTORCC`。

## 六、小结：入门阶段核心检查清单

回到开篇提出的四个基础问题，整个入门阶段的开发闭环可以收拢为四条日常检查项：

1. **选对控件再写交互**：多页切换用 `QStackedWidget::setCurrentIndex()`，限范围数字输入用 `QSpinBox`，避免把所有场景都塞给 `QLineEdit`。
2. **信号槽保持新式写法**：优先用函数指针 `connect`，多按钮复用一个槽优先用 Lambda 传参或 `QButtonGroup`；务必确保先 `new` 控件再 `connect`，头文件不漏前置声明。
3. **布局统一归口管理**：`QMainWindow` 的栅格布局挂到 `ui->centralwidget` 且先清除 `.ui` 里的旧布局；不混用 `setGeometry()`，按钮不想被拉伸就加 `setFixedSize()` 或 `Qt::AlignCenter`。
4. **定时与资源配对验证**：`QTimer` 注意毫秒单位与成员生命周期；`.qrc` 先建前缀再加文件，CMake 开启 `AUTORCC`，切图用 `setScaledContents(true)` 与 `pix.isNull()` 快速确认加载结果。
