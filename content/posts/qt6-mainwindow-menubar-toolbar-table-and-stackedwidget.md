---
title: "Qt 6 主窗口组件基础：菜单栏点击展开、工具栏、表格与栈容器翻页"
description: "围绕 QMainWindow 常见的四类基础界面区域展开入门教学：理清菜单栏 QMenu 与 QAction 的展开与信号选择，演示工具栏嵌入控件、QTableWidget 行列表头初始化以及 QStackedWidget 循环前进与后退翻页。"
date: 2026-12-19
tag: "Qt"
tags:
  - "Qt"
  - "C++"
  - "Widgets"
---

在 Qt Creator 的 UI 设计师里搭建 `QMainWindow` 窗口时，初学者往往很快会碰到两个具体的困惑：

- 在顶部菜单栏里建好了 `file` 和 `edit`，也给菜单项勾选了 `checkable` 并连上了槽函数，但运行时要么点开没反应，要么不知道该怎么让菜单项继续展开。
- 往界面里拖了工具栏、表格（`QTableWidget`）和栈容器（`QStackedWidget`）之后，不清楚它们和 `centralwidget` 栅格布局之间该怎么衔接，也不清楚多页切换的边界索引该怎么写才不越界。

这些问题都来自 `QMainWindow` 自带的分区结构与控件信号分工。把“菜单栏和工具栏属于外框、表格和栈容器放进中心区域”这一层结构理顺，再用对每个控件对应的信号，整个主窗口就能搭得很规整。

下文按四步依次梳理这些基础组件的写法：

1. **菜单栏 `QMenuBar`**：区分 `QMenu` 与 `QAction`，解决“点击不触发”和“点击如何展开”两个问题。
2. **工具栏 `QToolBar`**：给工具栏添加图标动作或直接嵌入按钮与输入框。
3. **表格 `QTableWidget`**：设置行列数量与水平表头标签，理清列数与表头数量的对应关系。
4. **栈容器 `QStackedWidget`**：配合“前进 / 后退”两个按钮实现多子页面的循环切换。

## 一、菜单栏 `QMenuBar`：分清展开机制与点击信号

菜单栏之所以容易让人困惑，是因为顶部的“一级标题”和下拉列表里的“具体条目”在 Qt 里属于两个不同的类：

- **`QMenu`（菜单容器）**：例如菜单栏上的 `file`、`edit`。它负责承载下拉列表，**只要里面添加了至少一个子项（`QAction`），程序运行后点击它就会自动向下展开**；如果下面什么子项都没加（例如一个空的 `edit`），点击时就不会弹出列表。
- **`QAction`（菜单动作）**：例如 `file` 下拉列表里的 `setting`、`add`、`del`。它是具体的执行条目，可以设置文字、图标（来自 `.qrc`）和快捷键（例如 `Ctrl+N`），也可以勾选 `checkable` 变成开关型条目。

```data title="QMenu 与 QAction 常用信号对照" note="给菜单项绑定点击事件时，最容易误选 checkableChanged，应改用 triggered 或 toggled。"
信号所属类 | 信号名 | 触发时机 | 典型用途
QMenu | aboutToShow() | 点击顶级菜单准备展开之前 | 在展开的同时执行逻辑或动态刷新子项
QAction | triggered(bool) | 用户点击菜单项或按下快捷键时 | 执行打开、保存、设置等操作（最常用）
QAction | toggled(bool) | checkable 动作的勾选状态变化时 | 控制面板显示隐藏、切换开关状态
QAction | checkableChanged(bool) | “是否允许勾选”属性本身被修改时 | 极少使用，用户点击菜单不会触发
```

从表中可以看出，如果把 `ui->actionsetting` 错连到了 `&QAction::checkableChanged`，点击菜单项时槽函数根本不会执行。正确的连接方式如下：

```cpp
// 响应勾选状态变化（直接把勾选结果 bool 传入槽函数）
connect(ui->actionsetting, &QAction::toggled,
        this, &MainWindow::onActionsettingToggled);

// 如果不是勾选开关，或者希望每次点击/按快捷键都触发，改连 triggered
connect(ui->actionsetting, &QAction::triggered,
        this, &MainWindow::onActionsettingTriggered);
```

注意不要在 Lambda 里把参数写死成固定常量（例如 `[this]() { onActionsettingToggled(true); }`），直接传函数指针或转发参数 `[this](bool checked) { ... }`，槽函数里才能拿到真实的勾选状态 `checked`。

```sketch title="QMainWindow 菜单栏的两种展开方式与信号流向" note="一级菜单有子项即自动下拉；在 UI 设计师中于某项右侧输入子项即可生成二级展开菜单。"
<svg viewBox="0 0 704 214">
  <rect class="panel" x="0" y="0" width="704" height="214" rx="12"/>
  <text class="caps" x="24" y="28">QMENUBAR EXPAND &amp; SIGNAL FLOW</text>

  <g class="node blue"><rect x="24" y="54" width="126" height="36" rx="4"/><text class="mid" x="87" y="72">menufile (QMenu)</text></g>
  <g class="node plain"><rect x="196" y="46" width="154" height="34" rx="4"/><text class="mid" x="273" y="63">actionsetting</text></g>
  <g class="node plain"><rect x="196" y="92" width="154" height="34" rx="4"/><text class="mid" x="273" y="109">actionadd / actiondel</text></g>
  <g class="node orange"><rect x="196" y="138" width="154" height="34" rx="4"/><text class="mid" x="273" y="155">二级 QMenu（可选）</text></g>

  <g class="node teal"><rect x="418" y="46" width="262" height="34" rx="4"/><text class="mid" x="549" y="63">triggered / toggled -&gt; 槽函数</text></g>
  <g class="node teal"><rect x="418" y="92" width="262" height="34" rx="4"/><text class="mid" x="549" y="109">triggered -&gt; 执行增删逻辑</text></g>
  <g class="node violet"><rect x="418" y="138" width="262" height="34" rx="4"/><text class="mid" x="549" y="155">悬停或点击 -&gt; 向右展开下级项</text></g>

  <path class="edge" d="M150 72 H172 V63 H192" marker-end="url(#arrow)"/>
  <path class="edge" d="M150 72 H172 V109 H192" marker-end="url(#arrow)"/>
  <path class="edge dash" d="M150 72 H172 V155 H192" marker-end="url(#arrow)"/>
  <path class="edge" d="M350 63 H414" marker-end="url(#arrow)"/>
  <path class="edge" d="M350 109 H414" marker-end="url(#arrow)"/>
  <path class="edge dash" d="M350 155 H414" marker-end="url(#arrow)"/>

  <text class="small mute" x="24" y="196">若想在点击顶级菜单展开的同时执行槽函数，连接 menufile 的 aboutToShow() 信号；空菜单不会下拉。</text>
</svg>
<svg viewBox="0 0 340 310">
  <rect class="panel" x="0" y="0" width="340" height="310" rx="12"/>
  <text class="caps" x="16" y="24">QMENUBAR SIGNAL FLOW</text>

  <g class="node blue"><rect x="64" y="40" width="212" height="34" rx="4"/><text class="mid" x="170" y="57">menufile (QMenu)</text></g>

  <g class="node plain"><rect x="16" y="102" width="132" height="34" rx="4"/><text class="mid" x="82" y="119">actionsetting</text></g>
  <g class="node teal"><rect x="174" y="102" width="150" height="34" rx="4"/><text class="mid" x="249" y="119">toggled / triggered</text></g>

  <g class="node plain"><rect x="16" y="154" width="132" height="34" rx="4"/><text class="mid" x="82" y="171">actionadd / del</text></g>
  <g class="node teal"><rect x="174" y="154" width="150" height="34" rx="4"/><text class="mid" x="249" y="171">triggered 槽函数</text></g>

  <g class="node orange"><rect x="16" y="206" width="132" height="34" rx="4"/><text class="mid" x="82" y="223">二级 QMenu</text></g>
  <g class="node violet"><rect x="174" y="206" width="150" height="34" rx="4"/><text class="mid" x="249" y="223">向右展开子菜单</text></g>

  <path class="edge" d="M170 74 V88 H82 V98" marker-end="url(#arrow)"/>
  <path class="edge" d="M148 119 H170" marker-end="url(#arrow)"/>
  <path class="edge" d="M148 171 H170" marker-end="url(#arrow)"/>
  <path class="edge dash" d="M148 223 H170" marker-end="url(#arrow)"/>

  <text class="small mute" x="16" y="268">顶级菜单至少有一个子项才会下拉展开</text>
  <text class="small mute" x="16" y="288">展开时执行逻辑请连接 aboutToShow()</text>
</svg>
```

此外，在 UI 设计师里如果想实现两类不同的“展开”效果，操作路径很明确：

- **展开二级子菜单**：展开 `file` 菜单后点中某一行，在它**右侧**出现的「在这里输入」框中输入子项并回车，Qt Designer 会自动把它升级成二级 `QMenu`。
- **点击菜单项展开或隐藏窗口里的某个面板**：给 `QAction` 勾选 `checkable`，连接 `toggled(bool checked)` 信号，在槽函数里调用目标控件的 `widget->setVisible(checked)` 即可。

## 二、工具栏 `QToolBar`：直接放入按钮和输入框

理顺菜单栏之后，主窗口顶部紧挨着菜单栏的常见区域就是工具栏 `QToolBar`。在 UI 设计师中右键主窗口选择**添加工具栏**后，就会生成 `ui->toolBar` 对象。

工具栏既可以复用菜单栏已有的 `QAction`（在 UI 设计师里把 Action 编辑器中的条目直接拖进工具栏），也可以在代码中通过 `addWidget()` 直接放入普通按钮或单行输入框：

```cpp
// 向工具栏嵌入一个“格式刷”按钮和一个搜索/输入栏
QPushButton *bt = new QPushButton("格式刷", this);
QLineEdit *ql = new QLineEdit(this);
ui->toolBar->addWidget(bt);
ui->toolBar->addWidget(ql);
```

通过 `addWidget()` 放入工具栏的控件，会自动沿着工具栏方向水平排布，并且工具栏被用户拖拽到窗口左侧或底部时也会跟着自适应排列，不需要额外放进 `centralwidget` 的栅格布局中。

## 三、表格 `QTableWidget`：行列数与表头的配合

接下来看放进中心区域 `centralwidget` 的数据展示控件 `QTableWidget`。无论是在 UI 设计师里拖出来还是用代码创建，初始化表格一般按四步走：放入布局、设定列数、设置表头文字、设定行数并按需填充单元格。

```cpp
// 1. 将 UI 中的表格放入栅格布局（第 5 行第 3 列，占 2 行 2 列）
grid->addWidget(ui->tableWidget, 5, 3, 2, 2);

// 2. 设置列数与水平表头
ui->tableWidget->setColumnCount(3);
QStringList headers;
headers << "t1" << "t2" << "t3";
ui->tableWidget->setHorizontalHeaderLabels(headers);

// 3. 设置行数
ui->tableWidget->setRowCount(14);

// 4. 填充指定单元格（行、列均从 0 开始）
ui->tableWidget->setItem(0, 0, new QTableWidgetItem("示例数据"));
```

这里有一个很常见的细节：**`setColumnCount()` 的数值必须先于 `setHorizontalHeaderLabels()` 设置，且两者数量要保持一致**。如果列表 `headers` 装了 3 个表头名（`t1`、`t2`、`t3`），但 `setColumnCount(2)` 只设了 2 列，多出来的第 3 个表头会被直接忽略，表格只会显示前两列。

## 四、栈容器 `QStackedWidget`：前进与后退循环翻页

最后看主窗口里用于切换不同功能界面的容器 `QStackedWidget`。它在视觉上像一摞叠在一起的卡片（例如 `page`、`page_2`、`page_3`），同一时刻只展示其中一张，通过 `setCurrentIndex(int index)` 指定要显示哪一页，用 `count()` 可以获取总页数。

在 UI 设计师里往 `stackedWidget` 添加多个页面（可给不同页面设不同背景色方便观察切换效果），再配上“前进”和“后退”两个按钮，就可以把它们连接到统一的分发槽函数中：

```cpp
// 构造函数中把栈容器与翻页按钮放入布局并绑定槽
grid->addWidget(ui->stackedWidget, 1, 3, 4, 2);
grid->addWidget(ui->pushButton,    5, 3); // 前进
grid->addWidget(ui->pushButton_2,  5, 4); // 后退

connect(ui->pushButton,   &QPushButton::clicked, this, [this]() { onSwitchPage(3); });
connect(ui->pushButton_2, &QPushButton::clicked, this, [this]() { onSwitchPage(4); });
```

编写循环翻页逻辑时，有一个顺序细节值得特别注意：**应当先更新页码 `widgetIndex`，再调用 `setCurrentIndex(widgetIndex)`**。如果先调用 `setCurrentIndex(widgetIndex)` 再自增，首次点击按钮时画面会停在原页，要点第二次才会真正翻动，而且前进和后退来回切换时还会出现“多点一下才调头”的错位感。

```cpp
// 推荐写法：先计算新索引，再立即切换页面
int num = ui->stackedWidget->count();
if (num <= 0) return;

if (pageIndex == 3) {
    // 前进：到达最后一页后回到第 0 页
    widgetIndex = (widgetIndex + 1) % num;
    ui->stackedWidget->setCurrentIndex(widgetIndex);
} else if (pageIndex == 4) {
    // 后退：到达第 0 页后绕回最后一页
    widgetIndex = (widgetIndex - 1 + num) % num;
    ui->stackedWidget->setCurrentIndex(widgetIndex);
}
```

```sketch title="QStackedWidget 三个页面的循环前进与后退索引流转" note="使用取余运算可把边界判断压成一行：前进 (i + 1) % N，后退 (i - 1 + N) % N。"
<svg viewBox="0 0 704 176">
  <rect class="panel" x="0" y="0" width="704" height="176" rx="12"/>
  <text class="caps" x="24" y="28">QSTACKEDWIDGET CYCLIC INDEX (COUNT = 3)</text>

  <g class="node blue"><rect x="64" y="64" width="144" height="44" rx="6"/><text class="mid" x="136" y="80">page (index = 0)</text><text class="small mid" x="136" y="98">浅蓝色页</text></g>
  <g class="node plain"><rect x="280" y="64" width="144" height="44" rx="6"/><text class="mid" x="352" y="80">page_2 (index = 1)</text><text class="small mid" x="352" y="98">默认背景页</text></g>
  <g class="node clay"><rect x="496" y="64" width="144" height="44" rx="6"/><text class="mid" x="568" y="80">page_3 (index = 2)</text><text class="small mid" x="568" y="98">暖红色页</text></g>

  <path class="edge" d="M208 78 H276" marker-end="url(#arrow)"/>
  <text class="small mid" x="242" y="68">前进 +1</text>
  <path class="edge" d="M424 78 H492" marker-end="url(#arrow)"/>
  <text class="small mid" x="458" y="68">前进 +1</text>

  <path class="edge dash" d="M280 96 H212" marker-end="url(#arrow)"/>
  <text class="small mid" x="246" y="114">后退 -1</text>
  <path class="edge dash" d="M496 96 H428" marker-end="url(#arrow)"/>
  <text class="small mid" x="462" y="114">后退 -1</text>

  <path class="edge" d="M568 64 V42 H136 V60" marker-end="url(#arrow)"/>
  <text class="small mid" x="352" y="36">前进回绕：2 -&gt; 0</text>
  <path class="edge dash" d="M136 108 V138 H568 V112" marker-end="url(#arrow)"/>
  <text class="small mid" x="352" y="154">后退回绕：0 -&gt; 2</text>
</svg>
<svg viewBox="0 0 340 278">
  <rect class="panel" x="0" y="0" width="340" height="278" rx="12"/>
  <text class="caps" x="16" y="24">STACKEDWIDGET INDEX (N = 3)</text>

  <g class="node blue"><rect x="86" y="42" width="168" height="40" rx="6"/><text class="mid" x="170" y="62">index = 0 (page)</text></g>
  <g class="node plain"><rect x="86" y="112" width="168" height="40" rx="6"/><text class="mid" x="170" y="132">index = 1 (page_2)</text></g>
  <g class="node clay"><rect x="86" y="182" width="168" height="40" rx="6"/><text class="mid" x="170" y="202">index = 2 (page_3)</text></g>

  <path class="edge" d="M150 82 V108" marker-end="url(#arrow)"/>
  <path class="edge" d="M150 152 V178" marker-end="url(#arrow)"/>
  <path class="edge dash" d="M190 112 V86" marker-end="url(#arrow)"/>
  <path class="edge dash" d="M190 182 V156" marker-end="url(#arrow)"/>

  <path class="edge" d="M86 202 H32 V62 H82" marker-end="url(#arrow)"/>
  <text class="small" x="14" y="132">2-&gt;0</text>
  <path class="edge dash" d="M254 62 H308 V202 H258" marker-end="url(#arrow)"/>
  <text class="small" x="282" y="132">0-&gt;2</text>

  <text class="small mute" x="16" y="252">先更新 widgetIndex，再调用 setCurrentIndex</text>
</svg>
```

此外在栅格布局里安排 `stackedWidget` 和翻页按钮时，要留意它们的行列范围不要重叠。如果 `stackedWidget` 已经占用了第 1 到第 4 行、第 3 到第 7 列，再把按钮放到第 2 行第 3 列就会叠在栈容器上，错开到下方或侧面的独立行/列即可。

## 五、小结

回到开头在 `QMainWindow` 搭建中遇到的两类问题，四块基础组件各自记住一条最关键的规则就能避免走弯路：

1. **菜单栏 `QMenuBar`**：`QMenu` 有子项即自动展开，点击具体条目连 `QAction::triggered` 或 `toggled`，不要误连 `checkableChanged`。
2. **工具栏 `QToolBar`**：直接用 `ui->toolBar->addWidget()` 嵌入按钮或输入框，与主区域布局互不干扰。
3. **表格 `QTableWidget`**：先 `setColumnCount()` 再 `setHorizontalHeaderLabels()`，确保列数和表头数量一致。
4. **栈容器 `QStackedWidget`**：翻页槽函数里先算出新索引再调用 `setCurrentIndex()`，并确保与翻页按钮在栅格中不占用重叠区域。
