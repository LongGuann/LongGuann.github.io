---
title: "Qt 6 定时器基础教程：无参信号的状态传递、QLCDNumber 计数与屏幕随机移动"
description: "围绕 QTimer::timeout 无参信号，系统讲解局部变量捕获陷阱与成员变量状态管理、QLCDNumber 实时计数与启停同步、基于 QScreen 与 QRandomGenerator 的边界安全随机移动，以及 Linux Wayland 下的移动限制与平滑动画替代方案。"
date: 2026-12-21
tag: "Qt"
tags:
  - "Qt"
  - "C++"
  - "Widgets"
---

用 `QTimer` 每秒刷新一次 `QLCDNumber` 数码管，再顺手让控件或窗口随机换个位置，听起来是 Qt 6 入门里最简单的几行代码。可真正动手写完并运行，初学者往往会在三个地方接连卡住：

- `QTimer::timeout()` 是一个无参信号。想把构造函数里的局部计数变量 `number_timer` 传进槽函数里自增，按值捕获会直接编译报错，改成引用捕获又会在程序跑起来后触发悬空引用。
- 用随机数改坐标时，要么忘了减去窗口自身宽高导致半个窗口飞出屏幕，要么没避开任务栏而被系统面板遮挡。
- 在 Linux 桌面环境下，同样的 `this->move(x, y)` 在有的机器上正常跳跃，换到 Wayland 会话后主窗口却一动不动。

这三个问题表面上分属 C++ 语法、坐标计算和桌面系统，根源其实只有一条：**定时器的回调函数是异步延迟执行的，它的生命周期独立于构造函数，而界面坐标又受限于窗口边框与操作系统显示协议的边界**。

下面按五个递进步骤，把 `QTimer` 驱动动态界面交互的基础写法完整拆解一遍：

1. **解决无参信号的状态传递**：弄清为什么局部计数变量不能直接交给 `timeout` 回调，对比类成员变量、Lambda 转发和 `mutable` 拷贝三种写法。
2. **联动 `QLCDNumber` 与启停按钮**：把计数刷新、初始显示和 `timer->isActive()` 暂停恢复统一起来，消除界面文字与定时状态的错位。
3. **计算不越界的随机坐标**：区分 `QScreen::availableGeometry()` 与 `frameGeometry()`，用 Qt 6 的 `QRandomGenerator` 安全生成合法坐标。
4. **处理 Linux Wayland 限制与动画升级**：解释 Wayland 拦截顶层窗口 `move()` 的原因，给出 XCB 测试方法、窗口内控件移动方案以及 `QPropertyAnimation` 平滑滑动写法。
5. **常见误区辨析与自测题**：整理高频排查清单，通过几道辨析题巩固定时器与 Lambda 捕获的底层机制。

## 一、无参信号怎么传状态：别把局部变量拖进异步回调

在 Qt 中，信号和槽有一条基本规则：**槽函数的参数个数不能多于信号的参数个数**。`QTimer::timeout()` 不带任何参数，因此不能直接把它连接到一个形如 `void updateLcd(int num)` 的带参槽函数。

很多人第一反应是在构造函数里定义一个局部计数器，然后用 Lambda 捕获它：

```cpp
// 错误示范 1：按值捕获默认是 const，++number_timer 无法通过编译
int number_timer = 0;
connect(timer, &QTimer::timeout, this, [this, number_timer]() {
    ++number_timer;
    ui->lcdNumber->display(number_timer);
});

// 错误示范 2：按引用捕获局部变量，构造函数结束后立即变成悬空引用
int number_timer = 0;
connect(timer, &QTimer::timeout, this, [this, &number_timer]() {
    ++number_timer; // 1 秒后触发时，原栈变量早已销毁，属于未定义行为
    ui->lcdNumber->display(number_timer);
});
```

这两段代码各自踩中了 C++ Lambda 的两个核心机制：

- **按值捕获 `[number_timer]`**：编译器生成的闭包类会把捕获到的变量作为普通成员变量存下来，但 `operator()` 默认带有 `const` 修饰，因此无法在函数体内修改它。
- **按引用捕获 `[&number_timer]`**：闭包里只保存了指向栈变量的引用。构造函数几微秒就执行完毕，局部栈帧随即回收；1 秒后 `timeout` 信号触发时，回调访问的是一块已经失效的栈内存，轻则数字乱跳，重则直接崩溃。

```sketch title="局部变量引用捕获在异步定时回调中必然悬空，状态必须托管给长生命周期对象" note="上：构造函数退出后局部变量销毁，1 秒后的定时回调访问失效栈内存；下：将计数器提升为 MainWindow 成员变量，生命周期与窗口绑定。"
<svg viewBox="0 0 704 252">
  <rect class="panel" x="0" y="0" width="704" height="118" rx="12"/>
  <text class="caps" x="20" y="26">错误做法：捕获构造函数的局部变量</text>
  <g class="node blue"><rect x="20" y="42" width="144" height="36" rx="4"/><text class="mid" x="92" y="60">构造函数栈帧</text></g>
  <g class="node plain"><rect x="190" y="42" width="136" height="36" rx="4"/><text class="mid" x="258" y="60">int count = 0</text></g>
  <path class="edge" d="M164 60 H186" marker-end="url(#arrow)"/>
  <path class="edge hot" d="M326 60 H374" marker-end="url(#arrow)"/>
  <text class="small accent mid" x="350" y="50">退栈销毁</text>
  <g class="node clay"><rect x="378" y="42" width="144" height="36" rx="4"/><text class="mid" x="450" y="60">1s 后触发 timeout</text></g>
  <path class="edge hot" d="M522 60 H554" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="558" y="42" width="126" height="36" rx="4"/><text class="mid" x="621" y="60">访问悬空引用</text></g>
  <text class="small mute" x="20" y="100">结论：信号槽是异步触发的，任何局部变量都不具备跨越构造函数的生命周期。</text>

  <rect class="panel" x="0" y="134" width="704" height="118" rx="12"/>
  <text class="caps" x="20" y="160">正确做法：提升为 MainWindow 成员变量</text>
  <g class="node teal"><rect x="20" y="176" width="164" height="36" rx="4"/><text class="mid" x="102" y="194">this-&gt;number_timer</text></g>
  <path class="edge" d="M184 194 H232" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="236" y="176" width="136" height="36" rx="4"/><text class="mid" x="304" y="194">随窗口持续存活</text></g>
  <path class="edge" d="M372 194 H420" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="424" y="176" width="126" height="36" rx="4"/><text class="mid" x="487" y="194">每次 timeout</text></g>
  <path class="edge" d="M550 194 H576" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="580" y="176" width="104" height="36" rx="4"/><text class="mid" x="632" y="194">安全自增刷新</text></g>
  <text class="small mute" x="20" y="234">结论：按钮暂停、清零重置与定时回调共享同一份成员状态，无悬空风险。</text>
</svg>
<svg viewBox="0 0 340 356">
  <rect class="panel" x="0" y="0" width="340" height="170" rx="12"/>
  <text class="caps" x="16" y="24">错误：捕获局部变量</text>
  <g class="node blue"><rect x="16" y="38" width="136" height="34" rx="4"/><text class="mid" x="84" y="55">构造函数栈帧</text></g>
  <path class="edge" d="M152 55 H180" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="184" y="38" width="140" height="34" rx="4"/><text class="mid" x="254" y="55">int count = 0</text></g>
  <path class="edge hot" d="M254 72 V102" marker-end="url(#arrow)"/>
  <text class="small accent" x="262" y="92">退栈销毁</text>
  <g class="node clay"><rect x="16" y="106" width="136" height="34" rx="4"/><text class="mid" x="84" y="123">1s 后 timeout</text></g>
  <path class="edge hot" d="M152 123 H180" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="184" y="106" width="140" height="34" rx="4"/><text class="mid" x="254" y="123">访问悬空引用</text></g>
  <text class="small mute" x="16" y="158">异步触发时局部栈内存已失效。</text>

  <rect class="panel" x="0" y="186" width="340" height="170" rx="12"/>
  <text class="caps" x="16" y="210">正确：MainWindow 成员变量</text>
  <g class="node teal"><rect x="16" y="224" width="152" height="34" rx="4"/><text class="mid" x="92" y="241">this-&gt;number_timer</text></g>
  <path class="edge" d="M168 241 H192" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="196" y="224" width="128" height="34" rx="4"/><text class="mid" x="260" y="241">随窗口存活</text></g>
  <path class="edge" d="M260 258 V288" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="16" y="292" width="136" height="34" rx="4"/><text class="mid" x="84" y="309">每次 timeout</text></g>
  <path class="edge" d="M152 309 H180" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="184" y="292" width="140" height="34" rx="4"/><text class="mid" x="254" y="309">安全自增刷新</text></g>
  <text class="small mute" x="16" y="344">多槽函数共享状态，支持清零与暂停。</text>
</svg>
```

在 Qt 工程中，往无参定时信号里引入状态一共有三种合法方案，适用边界非常清晰：

```data title="QTimer::timeout 无参信号携带状态的三种合法方案对比" note="实际工程中绝大多数场景优先选择方案一，仅在一次性临时演示中考虑方案三。"
方案 | 写法特征 | 外部按钮能否重置 | 推荐程度
类成员变量 | 在头文件中定义 int number_timer = 0 | 可以，所有成员槽直接读写 | 最推荐
Lambda 参数转发 | 成员变量配合 [this]() { updateLcd(++number_timer); } | 可以，逻辑抽离到独立成员函数 | 推荐
mutable 按值拷贝 | [this, count = 0]() mutable { ++count; } | 不可以，状态封闭在闭包副本内 | 仅限临时测试
```

如果把 `int number_timer = 0;` 写进 `mainwindow.h` 的 `private:` 区域，不仅定时回调能读写它，后面想加一个“归零”按钮时，也只需在按钮槽函数里写 `number_timer = 0; ui->lcdNumber->display(0);` 即可。

## 二、驱动 QLCDNumber 实时计数与启停按钮联动

解决了状态存放的位置，下一个常见问题是界面显示与定时器状态脱节：比如把 `ui->lcdNumber->display(number_timer)` 写在构造函数末尾，结果程序启动时显示了一个 `0`，之后每隔 1 秒只在控制台打印日志，数码管却始终不动。

原因很简单：**`QLCDNumber` 不会自动监听某个整数变量的变化**。它只在你主动调用 `display(...)` 时重绘一次，所以刷新语句必须放进 `timeout` 回调内部。

一个结构清晰的定时器计数实现由三部分组成：

1. **头文件中声明成员变量**：保存 `QTimer *timer`、控制按钮指针以及计数器 `int number_timer = 0`。
2. **构造函数中完成初始显示、连接信号与启动定时**：把初始值先显示到数码管，再连接 `timeout` 回调并调用 `timer->start(1000)`（单位毫秒，1000 表示每秒触发一次）。
3. **在按钮槽中按 `timer->isActive()` 切换启停**：用定时器的真实运行态决定暂停还是继续，并同步更新按钮文字。

```cpp
// mainwindow.h（private 成员）
int number_timer = 0;
QTimer *timer = nullptr;
QPushButton *btn_timer = nullptr;

// mainwindow.cpp（构造函数片段）
timer = new QTimer(this);
btn_timer = new QPushButton("暂停", this); // 既然启动后立即计时，初始文字与运行态保持一致

ui->lcdNumber->display(number_timer);

connect(btn_timer, &QPushButton::clicked, this, [this]() {
    if (timer->isActive()) {
        timer->stop();
        btn_timer->setText("继续");
    } else {
        timer->start(); // 无参 start() 自动沿用之前设置好的 1000ms 间隔
        btn_timer->setText("暂停");
    }
});

connect(timer, &QTimer::timeout, this, [this]() {
    ++number_timer;
    ui->lcdNumber->display(number_timer);
});

timer->start(1000);
```

这里有一个容易忽略的细节：`timer->stop()` 停止定时器后，重新恢复只需要调用无参的 `timer->start()`，它会自动沿用先前通过 `start(1000)` 设定的时间间隔，不需要在两个地方重复写魔法数字 `1000`。另外，如果定时器在构造函数中立即启动，按钮初始文字设为 `"暂停"`，点击后切为 `"继续"`，能避免“已经开始计时但按钮还写着计时”的交互割裂。

## 三、结合 QRandomGenerator 实现不越界的随机移动

定时计数跑通之后，我们可以在同一个 `timeout` 回调里加入随机位移效果，让数码管或整个主窗口随着节拍变换位置。在 Qt 6 中，旧版 Qt 5 的 `qrand()` 和 `qsrand()` 已经被正式移除，随机数统一由 `QRandomGenerator::global()` 生成。

最常用的整数随机接口是 `bounded`：

- `QRandomGenerator::global()->bounded(highest)`：返回区间 $[0, \text{highest})$ 内的随机整数，要求 `highest > 0`。
- `QRandomGenerator::global()->bounded(lowest, highest)`：返回区间 $[\text{lowest}, \text{highest})$ 内的随机整数，要求 `highest > lowest`。

接下来要区分两种截然不同的移动目标：

### 1. 在主窗口内部随机移动子控件

如果只想让 `ui->lcdNumber` 在主窗口客户区内乱跳，直接调用 `setGeometry(x, y, w, h)` 或 `move(x, y)` 即可。它的坐标系原点是父窗口左上角，只要把最大随机范围限制在父窗口宽高减去控件宽高之内，就不会跑出窗口边界：

```cpp
int maxX = qMax(0, ui->centralwidget->width() - ui->lcdNumber->width());
int maxY = qMax(0, ui->centralwidget->height() - ui->lcdNumber->height());

int rand_x = maxX > 0 ? QRandomGenerator::global()->bounded(maxX + 1) : 0;
int rand_y = maxY > 0 ? QRandomGenerator::global()->bounded(maxY + 1) : 0;
ui->lcdNumber->move(rand_x, rand_y);
```

使用 `move(rand_x, rand_y)` 而不必每次重写 `setGeometry(x, y, 500, 200)`，好处是能保留控件在 UI 设计器里设定好的宽高，避免硬编码尺寸。

### 2. 在整个电脑屏幕上随机移动主窗口

如果想让整个 `MainWindow` 在电脑屏幕范围内随机移动，就需要先向操作系统查询当前屏幕的可用区域。这里有两个必须配对使用的概念：

- **`QScreen::availableGeometry()`** 而非 `geometry()`：`availableGeometry()` 会自动扣掉顶部状态栏或底部任务栏区域，避免窗口被系统面板遮住。
- **`this->frameGeometry().size()`** 而非 `this->size()`：`frameGeometry()` 把操作系统的标题栏和窗口外框厚度都算在内，这样计算出来的右边界和下边界才不会把窗口挤出屏幕之外。

```sketch title="屏幕可用区域 availableGeometry 与窗口外框 frameGeometry 共同决定合法坐标范围" note="左上角坐标落入绿色安全区时，窗口整体（含标题栏和边框）不会越界也不会被任务栏遮挡。"
<svg viewBox="0 0 704 236">
  <rect class="panel" x="0" y="0" width="704" height="236" rx="12"/>
  <text class="caps" x="20" y="26">SCREEN GEOMETRY VS AVAILABLE GEOMETRY</text>

  <rect class="window" x="24" y="40" width="416" height="176" rx="6"/>
  <g class="node plain"><rect x="24" y="186" width="416" height="30" rx="4"/><text class="small mid" x="232" y="201">系统任务栏 / Dock（availableGeometry 自动排除）</text></g>

  <g class="node teal"><rect x="34" y="50" width="236" height="72" rx="4"/><text class="mid" x="152" y="76">合法左上角坐标区域</text><text class="small mid" x="152" y="98">x ∈ [0, maxX]，y ∈ [0, maxY]</text></g>
  <g class="node blue"><rect x="270" y="122" width="160" height="58" rx="4"/><text class="mid" x="350" y="144">主窗口外框尺寸</text><text class="small mid" x="350" y="164">frameGeometry().size()</text></g>

  <path class="edge dash" d="M270 122 V50"/>
  <path class="edge dash" d="M270 122 H34"/>

  <g class="node violet"><rect x="466" y="48" width="214" height="74" rx="6"/><text class="b mid" x="573" y="72">边界计算公式</text><text class="mono mid" x="573" y="94">maxX = area.w - win.w</text><text class="mono mid" x="573" y="110">maxY = area.h - win.h</text></g>
  <g class="node orange"><rect x="466" y="138" width="214" height="72" rx="6"/><text class="b mid" x="573" y="162">越界保护</text><text class="small mid" x="573" y="182">用 qMax(0, ...) 防止负值</text><text class="small mid" x="573" y="198">bounded 参数必须大于 0</text></g>
</svg>
<svg viewBox="0 0 340 318">
  <rect class="panel" x="0" y="0" width="340" height="318" rx="12"/>
  <text class="caps" x="16" y="24">屏幕安全坐标区域</text>

  <rect class="window" x="16" y="38" width="308" height="162" rx="6"/>
  <g class="node plain"><rect x="16" y="172" width="308" height="28" rx="4"/><text class="small mid" x="170" y="186">任务栏（availableGeometry 排除）</text></g>
  <g class="node teal"><rect x="24" y="46" width="176" height="62" rx="4"/><text class="mid" x="112" y="68">合法左上角区域</text><text class="small mid" x="112" y="88">[0, maxX] × [0, maxY]</text></g>
  <g class="node blue"><rect x="200" y="108" width="116" height="58" rx="4"/><text class="mid" x="258" y="128">主窗口外框</text><text class="small mid" x="258" y="148">frameGeometry</text></g>

  <g class="node violet"><rect x="16" y="214" width="308" height="42" rx="6"/><text class="mono mid" x="170" y="235">maxX = area.w - win.w，maxY = area.h - win.h</text></g>
  <g class="node orange"><rect x="16" y="264" width="308" height="40" rx="6"/><text class="small mid" x="170" y="284">用 qMax(0, ...) 防负值，确保 bounded 参数大于 0</text></g>
</svg>
```

对应的完整实现只需引入 `<QGuiApplication>`、`<QScreen>` 与 `<QRandomGenerator>`，并注意对多显示器偏移 `area.x()`、`area.y()` 做累加：

```cpp
QScreen *scr = this->screen();
if (!scr) {
    scr = QGuiApplication::primaryScreen();
}
if (!scr) return;

QRect area = scr->availableGeometry();
QSize winSize = this->frameGeometry().size();

int maxX = qMax(0, area.width() - winSize.width());
int maxY = qMax(0, area.height() - winSize.height());

int x = area.x() + (maxX > 0 ? QRandomGenerator::global()->bounded(maxX + 1) : 0);
int y = area.y() + (maxY > 0 ? QRandomGenerator::global()->bounded(maxY + 1) : 0);

this->move(x, y);
```

注意最后一步给 `bounded` 传入的是 `maxX + 1`，因为 `bounded(n)` 是左闭右开区间 $[0, n)$，加 1 才能让坐标刚好取到最右侧边缘 `maxX`。

## 四、Linux Wayland 的移动限制与平滑动画升级

把上面的主窗口随机移动代码放到现代 Linux 发行版（如默认开启 Wayland 的 Ubuntu、Fedora 或 Arch 桌面）上运行，很可能会遇到一个令人困惑的现象：代码没有报错，日志里的 `x`、`y` 也在不断变化，但主窗口却牢牢定在原地不动。

这并不是 Qt 6 的 Bug，而是 **Wayland 显示协议的安全设计**：

- 在传统的 **X11** 体系下，任意客户端程序都可以查询和修改顶层窗口在全局屏幕上的绝对坐标。
- 在 **Wayland** 体系下，窗口全局位置完全由合成器（Compositor）掌控，协议刻意不向普通应用开放设置顶层窗口全局坐标的接口，以防恶意程序伪造位置或劫持点击。因此 `QWidget::move()` 对顶层窗口的调用会被静默忽略。

面对这一差异，可以根据实际目标选择三种对应策略：

```sketch title="移动目标与桌面协议共同决定实现方式" note="移动窗口内部子控件在所有平台均有效；移动顶层窗口在 Linux Wayland 下需要切至 XCB 或改用子控件方案。"
<svg viewBox="0 0 704 206">
  <rect class="panel" x="0" y="0" width="704" height="206" rx="12"/>
  <text class="caps" x="20" y="26">DECISION：随机位移的三条实现路径</text>

  <g class="node blue"><rect x="20" y="84" width="136" height="40" rx="6"/><text class="mid" x="88" y="104">移动什么对象？</text></g>

  <path class="edge" d="M156 104 H196 V56 H224" marker-end="url(#arrow)"/>
  <path class="edge" d="M156 104 H224" marker-end="url(#arrow)"/>
  <path class="edge" d="M156 104 H196 V156 H224" marker-end="url(#arrow)"/>

  <g class="node teal"><rect x="228" y="38" width="184" height="36" rx="4"/><text class="mid" x="320" y="56">窗口内部子控件</text></g>
  <path class="edge" d="M412 56 H452" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="456" y="38" width="228" height="36" rx="4"/><text class="mid" x="570" y="56">child-&gt;move()，全平台直接生效</text></g>

  <g class="node orange"><rect x="228" y="86" width="184" height="36" rx="4"/><text class="mid" x="320" y="104">顶层窗口（X11 / Win）</text></g>
  <path class="edge" d="M412 104 H452" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="456" y="86" width="228" height="36" rx="4"/><text class="mid" x="570" y="104">this-&gt;move() 或属性动画</text></g>

  <g class="node clay"><rect x="228" y="138" width="184" height="36" rx="4"/><text class="mid" x="320" y="156">顶层窗口（Wayland）</text></g>
  <path class="edge hot" d="M412 156 H452" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="456" y="138" width="228" height="36" rx="4"/><text class="mid" x="570" y="156">指定 QT_QPA_PLATFORM=xcb 测试</text></g>
</svg>
<svg viewBox="0 0 340 274">
  <rect class="panel" x="0" y="0" width="340" height="274" rx="12"/>
  <text class="caps" x="16" y="24">随机位移三条路径</text>

  <g class="node teal"><rect x="16" y="40" width="308" height="60" rx="6"/><text class="b mid" x="170" y="60">1. 移动窗口内部子控件</text><text class="small mid" x="170" y="82">child-&gt;move()，X11 / Wayland / Win 全支持</text></g>
  <g class="node orange"><rect x="16" y="114" width="308" height="60" rx="6"/><text class="b mid" x="170" y="134">2. 移动顶层窗口（X11 / Windows）</text><text class="small mid" x="170" y="156">this-&gt;move() 或 QPropertyAnimation</text></g>
  <g class="node clay"><rect x="16" y="188" width="308" height="66" rx="6"/><text class="b mid" x="170" y="208">3. 移动顶层窗口（Linux Wayland）</text><text class="small mid" x="170" y="228">协议禁止自设全局坐标</text><text class="small mid" x="170" y="244">启动时加 QT_QPA_PLATFORM=xcb 验证</text></g>
</svg>
```

在 Linux Wayland 环境下，如果想本地验证顶层窗口随机移动，只需在启动命令前指定 XCB（XWayland）平台插件：

```bash
QT_QPA_PLATFORM=xcb ./build/timer
```

在 Qt Creator 中也可以打开 **Projects → Run → Environment**，添加环境变量 `QT_QPA_PLATFORM=xcb`。

如果觉得直接调用 `move(x, y)` 像瞬移一样生硬，还可以引入 `<QPropertyAnimation>`，把目标对象（子控件或顶层窗口）的 `"pos"` 属性做成平滑缓动动画：

```cpp
auto *anim = new QPropertyAnimation(ui->lcdNumber, "pos", this);
anim->setDuration(500);
anim->setStartValue(ui->lcdNumber->pos());
anim->setEndValue(QPoint(rand_x, rand_y));
anim->setEasingCurve(QEasingCurve::OutCubic);
anim->start(QAbstractAnimation::DeleteWhenStopped);
```

设置 `QAbstractAnimation::DeleteWhenStopped` 后，动画播放完毕会自动释放内存，无需手动 `delete`。

## 五、常见问题排查与自测题

把前面四个环节串起来，实际编码中最容易疏忽的地方集中在下面四点：

- **构造函数局部计数变量被捕获**：只要变量需要在多次信号触发之间保留或被其他按钮修改，一律声明为类成员变量。
- **只在构造函数调用一次 `display()`**：`QLCDNumber` 不会自动绑定变量，每次数值更新后都必须再次调用 `display()`。
- **`bounded(0)` 触发断言崩溃**：当窗口尺寸大于或等于屏幕可用尺寸时，`width - winWidth` 可能为 0 或负数，调用 `bounded` 前务必用 `qMax(0, ...)` 与 `> 0` 分支兜底。
- **Wayland 环境下误以为 `move()` 写错了**：先用 `qDebug()` 确认坐标确实在变，再切到 `QT_QPA_PLATFORM=xcb` 或改为移动子控件，就能立刻区分是代码逻辑问题还是显示协议限制。

最后用三道简短的自测题检验理解：

1. **为什么 `[this, count = 0]() mutable { ++count; }` 能通过编译且不会悬空，但实际项目中仍然优先推荐类成员变量？**
   答案：`mutable` 按值拷贝把变量存进闭包对象自身，生命周期随连接存在，因此不会悬空；但这份副本对外完全不可见，后续若增加“清零”“保存记录”等按钮，其他槽函数无法访问或重置它。
2. **为什么计算屏幕随机坐标的上限时要写 `area.width() - this->frameGeometry().width()`，而不是 `area.width() - this->width()`？**
   答案：`this->width()` 和 `this->height()` 只包含窗口内部客户区，不含操作系统的标题栏和边框；用 `frameGeometry()` 才能把整窗外框算进去，防止底部或右侧超出屏幕边界。
3. **调用 `timer->stop()` 暂停后，为什么再次恢复只需写 `timer->start()` 而不是 `timer->start(1000)`？**
   答案：`QTimer` 对象内部会记住上一次设置的 `interval` 属性，无参 `start()` 会沿用原有间隔重启定时，避免在多处重复硬编码时间间隔。

回到开头遇到的三个卡点：把计数器交给窗口成员变量管理，把坐标限制在 `availableGeometry()` 减去 `frameGeometry()` 的安全区域内，再认清 Wayland 对顶层窗口坐标的限制，一个定时刷新、可暂停、不越界且跨平台可控的 Qt 6 动态界面就完整跑通了。
