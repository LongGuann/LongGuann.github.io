---
title: "Qt 6 简易计算器实战：栅格排版、16 键单槽复用与四个常见边界问题"
description: "以不涉及混合运算的 Qt 6 四则计算器为例，演示 5 行 4 列 QGridLayout 界面搭建、16 个按键复用单个槽函数的批量绑定写法，并逐项排查判空字符串、除零后追加数字、负数再做减法与头文件初始化四个真实边界问题。"
date: 2026-12-19
tag: "Qt"
tags:
  - "Qt"
  - "C++"
  - "Widgets"
---

动手做一个只支持加减乘除（不需要混合运算，例如输入 `12+36=` 显示 `48`）的简易计算器，是巩固 Qt 6 栅格布局和信号槽最直接的入门项目。但真正从零写完并拿去点一遍，通常会立刻撞上两类问题：

- 界面上足足有 16 个按钮（数字 `0` 到 `9`、四则运算符、清零 `C` 和等号 `=`），如果每个按钮都手写一份 `connect` 和一个槽函数，代码会又长又重复。
- 好不容易让 `12+36=` 跑通了，稍微多点几下就会发现边界问题接连冒出来：空着直接点 `+` 居然能输进去、算完 `9/0=` 显示 `Error` 后点 `5` 变成了 `Error5`、算完 `3-5=` 得到 `-2` 再接着减 `1` 居然算不出来。

这两类问题的根源都很简单：**控件绑定没有把共性抽到循环和单个槽函数里，表达式解析也没有考虑 `QString` 判空、错误态清理和首字符负号**。下面按四步把这套简易计算器从界面到边界逻辑完整走一遍：

1. **界面与批量绑定**：搭建 5 行 4 列 `QGridLayout`，把 16 个按钮统一绑定到同一个槽函数。
2. **四分支核心计算逻辑**：只用两个状态变量（当前运算符 `op` 和算完标志 `isFinished`）处理全部按键。
3. **四个真实边界问题排查**：逐个复现并修正空字符串判断、`Error` 拼接、负数再减法与头文件初始化问题。
4. **验证清单**：用一组最小测试用例检验四则计算器的全部常见操作路径。

## 一、界面搭建与 16 键单槽复用

简易计算器的界面结构很规整：顶部第 0 行是一个横跨 4 列的单行输入框 `QLineEdit`，下方第 1 到第 4 行是 4×4 共 16 个按钮。

输入框建议设成只读且右对齐，更符合计算器的使用习惯：

```cpp
edit = new QLineEdit(this);
edit->setPlaceholderText("please cin data");
edit->setReadOnly(true);            // 禁止键盘乱输，只通过按键输入
edit->setAlignment(Qt::AlignRight); // 数字右对齐显示
```

把 16 个按钮按行列放入 `QGridLayout` 后，不需要手写 16 遍 `setFont` 和 16 遍 `connect`。哪怕前面已经逐个 `new` 出了 16 个按钮指针，也只需把它们收进一个指针数组，用一个范围 `for` 循环就能统一设字体，并通过 Lambda 把每个按钮自身的文字 `btn->text()` 转发给同一个槽函数 `onBtnClicked(const QString &text)`：

```cpp
QPushButton *allBtns[] = {
    btn_1,    btn_2, btn_3,     btn_add,
    btn_4,    btn_5, btn_6,     btn_subtraction,
    btn_7,    btn_8, btn_9,     btn_multiplication,
    btn_rest, btn_0, btn_equal, btn_division
};

for (QPushButton *btn : allBtns) {
    btn->setFont(myFont_18);
    connect(btn, &QPushButton::clicked, this, [this, btn]() {
        onBtnClicked(btn->text());
    });
}
```

如果想让建界面的代码更短，也可以直接用 `const QString btnTexts[4][4]` 二维数组配合双层 `for` 循环一次完成 `new`、`addWidget` 和 `connect`。两种写法在底层完全等价，核心都是把 16 路点击汇聚到**单个带参槽函数**中。

```sketch title="16 个计算器按键通过指针数组统一汇聚到单个槽函数" note="循环内用 Lambda 捕获 btn 指针，点击任意按钮时将按钮文字传入 onBtnClicked。"
<svg viewBox="0 0 704 218">
  <rect class="panel" x="0" y="0" width="332" height="218" rx="12"/>
  <text class="caps" x="20" y="26">5x4 QGRIDLAYOUT</text>
  <g class="node blue"><rect x="20" y="42" width="292" height="28" rx="4"/><text class="mid" x="166" y="56">Row 0：edit（跨 4 列，右对齐）</text></g>
  <g class="node plain"><rect x="20" y="78" width="66" height="26" rx="4"/><text class="mid" x="53" y="91">1</text></g>
  <g class="node plain"><rect x="95" y="78" width="66" height="26" rx="4"/><text class="mid" x="128" y="91">2</text></g>
  <g class="node plain"><rect x="170" y="78" width="66" height="26" rx="4"/><text class="mid" x="203" y="91">3</text></g>
  <g class="node orange"><rect x="245" y="78" width="67" height="26" rx="4"/><text class="mid" x="278" y="91">+</text></g>

  <g class="node plain"><rect x="20" y="110" width="66" height="26" rx="4"/><text class="mid" x="53" y="123">4</text></g>
  <g class="node plain"><rect x="95" y="110" width="66" height="26" rx="4"/><text class="mid" x="128" y="123">5</text></g>
  <g class="node plain"><rect x="170" y="110" width="66" height="26" rx="4"/><text class="mid" x="203" y="123">6</text></g>
  <g class="node orange"><rect x="245" y="110" width="67" height="26" rx="4"/><text class="mid" x="278" y="123">-</text></g>

  <g class="node plain"><rect x="20" y="142" width="66" height="26" rx="4"/><text class="mid" x="53" y="155">7</text></g>
  <g class="node plain"><rect x="95" y="142" width="66" height="26" rx="4"/><text class="mid" x="128" y="155">8</text></g>
  <g class="node plain"><rect x="170" y="142" width="66" height="26" rx="4"/><text class="mid" x="203" y="155">9</text></g>
  <g class="node orange"><rect x="245" y="142" width="67" height="26" rx="4"/><text class="mid" x="278" y="155">*</text></g>

  <g class="node clay"><rect x="20" y="174" width="66" height="26" rx="4"/><text class="mid" x="53" y="187">C</text></g>
  <g class="node plain"><rect x="95" y="174" width="66" height="26" rx="4"/><text class="mid" x="128" y="187">0</text></g>
  <g class="node teal"><rect x="170" y="174" width="66" height="26" rx="4"/><text class="mid" x="203" y="187">=</text></g>
  <g class="node orange"><rect x="245" y="174" width="67" height="26" rx="4"/><text class="mid" x="278" y="187">/</text></g>

  <rect class="panel" x="356" y="0" width="348" height="218" rx="12"/>
  <text class="caps" x="376" y="26">SINGLE SLOT DISPATCH</text>
  <g class="node blue"><rect x="376" y="88" width="128" height="44" rx="4"/><text class="mid" x="440" y="104">onBtnClicked</text><text class="small mid" x="440" y="122">(btn-&gt;text())</text></g>

  <g class="node clay"><rect x="546" y="44" width="138" height="30" rx="4"/><text class="mid" x="615" y="59">"C"：清零重置</text></g>
  <g class="node orange"><rect x="546" y="84" width="138" height="30" rx="4"/><text class="mid" x="615" y="99">"+ - * /"：记录 op</text></g>
  <g class="node teal"><rect x="546" y="124" width="138" height="30" rx="4"/><text class="mid" x="615" y="139">"="：拆分并计算</text></g>
  <g class="node plain"><rect x="546" y="164" width="138" height="30" rx="4"/><text class="mid" x="615" y="179">"0"~"9"：追加数字</text></g>

  <path class="edge" d="M332 110 H372" marker-end="url(#arrow)"/>
  <path class="edge" d="M504 110 H524 V59 H542" marker-end="url(#arrow)"/>
  <path class="edge" d="M504 110 H524 V99 H542" marker-end="url(#arrow)"/>
  <path class="edge" d="M504 110 H524 V139 H542" marker-end="url(#arrow)"/>
  <path class="edge" d="M504 110 H524 V179 H542" marker-end="url(#arrow)"/>
</svg>
<svg viewBox="0 0 340 248">
  <rect class="panel" x="0" y="0" width="340" height="248" rx="12"/>
  <text class="caps" x="16" y="24">16 BUTTONS -&gt; 1 SLOT</text>
  <g class="node blue"><rect x="16" y="102" width="118" height="44" rx="4"/><text class="mid" x="75" y="118">onBtnClicked</text><text class="small mid" x="75" y="136">(text)</text></g>

  <g class="node clay"><rect x="172" y="42" width="152" height="34" rx="4"/><text class="mid" x="248" y="59">"C"：清零重置</text></g>
  <g class="node orange"><rect x="172" y="90" width="152" height="34" rx="4"/><text class="mid" x="248" y="107">"+ - * /"：记录 op</text></g>
  <g class="node teal"><rect x="172" y="138" width="152" height="34" rx="4"/><text class="mid" x="248" y="155">"="：拆分并计算</text></g>
  <g class="node plain"><rect x="172" y="186" width="152" height="34" rx="4"/><text class="mid" x="248" y="203">"0"~"9"：追加数字</text></g>

  <path class="edge" d="M134 124 H152 V59 H168" marker-end="url(#arrow)"/>
  <path class="edge" d="M134 124 H152 V107 H168" marker-end="url(#arrow)"/>
  <path class="edge" d="M134 124 H152 V155 H168" marker-end="url(#arrow)"/>
  <path class="edge" d="M134 124 H152 V203 H168" marker-end="url(#arrow)"/>
</svg>
```

## 二、四分支核心计算逻辑

因为不涉及混合运算，整个计算器只需要在 `mainwindow.h` 中维护三个简单成员：

- `QLineEdit *edit = nullptr;`：显示当前表达式或结果。
- `QString op;`：记住用户按下的运算符（`"+"`、`"-"`、`"*"`、`"/"`）；未按运算符时为空。
- `bool isFinished = false;`：标记刚刚是否刚按过 `=` 算出结果。

在 `onBtnClicked(const QString &text)` 里按按键类型分成四个清晰的分支：

1. **清零键 `"C"`**：清空输入框 `edit->clear()`，清空 `op.clear()`，并把 `isFinished = false;`（注意与按钮上的大小写保持一致）。
2. **运算符键 `+ - * /`**：仅在输入框非空、不是 `"Error"` 且尚未输入过运算符时，记录 `op = text`，把运算符拼到输入框末尾，并把 **`isFinished = false;`**（这一行很关键，否则按完 `12+36=` 得到 `48` 后继续按 `+5`，按 `5` 时会把 `48+` 误清空）。
3. **等号键 `"="`**：切分左右两个操作数转成 `double`，按 `op` 算出结果（除法先判断除数为 0），写回 `edit`，清空 `op` 并标记 `isFinished = true`。
4. **数字键 `"0"` 到 `"9"`**：如果当前显示 `"Error"` 或 `isFinished` 为 `true`，先清空输入框再追加数字，同时将 `isFinished` 复位为 `false`。

完整参考实现如下：

```cpp
void MainWindow::onBtnClicked(const QString &text)
{
    // 1. 清零键 "C"
    if (text == "C") {
        edit->clear();
        op.clear();
        isFinished = false;
        return;
    }

    // 2. 运算符 "+" "-" "*" "/"
    if (text == "+" || text == "-" || text == "*" || text == "/") {
        if (!edit->text().isEmpty() && edit->text() != "Error" && op.isEmpty()) {
            op = text;
            edit->setText(edit->text() + op);
            isFinished = false; // 基于上次结果继续运算，不要清空已有内容
        }
        return;
    }

    // 3. 等号 "="
    if (text == "=") {
        if (op.isEmpty()) return;

        QString expr = edit->text();
        int pos = expr.indexOf(op, 1); // 从下标 1 开始找，跳过开头的负号 '-'
        if (pos == -1 || pos == expr.size() - 1) return;

        double a = expr.left(pos).toDouble();
        double b = expr.mid(pos + 1).toDouble();
        double res = 0;

        if (op == "+") {
            res = a + b;
        } else if (op == "-") {
            res = a - b;
        } else if (op == "*") {
            res = a * b;
        } else if (op == "/") {
            if (b == 0) {
                edit->setText("Error");
                op.clear();
                isFinished = false;
                return;
            }
            res = a / b;
        }

        edit->setText(QString::number(res));
        op.clear();
        isFinished = true;
        return;
    }

    // 4. 数字键 "0"~"9"
    if (text >= "0" && text <= "9") {
        if (edit->text() == "Error" || isFinished) {
            edit->clear();
            isFinished = false;
        }
        edit->setText(edit->text() + text);
    }
}
```

## 三、四个最容易踩到的真实边界问题

上面这段代码看似只有几十行，但在实际手写时，有四个非常具体的细节最容易出错。

### 1. 判断输入框是否为空，不能写 `edit->text() != nullptr`

`edit->text()` 返回的是 `QString` 值对象，而不是 C 风格指针。在 Qt 中，输入框清空后得到的是空字符串 `""`，它与 `nullptr` 比较的语义并不等同于“字符串为空”。如果写成 `edit->text() != nullptr`，用户刚清零后直接点 `+` 号，依然会把 `+` 输进输入框。正确做法是统一调用 `!edit->text().isEmpty()`。

### 2. 显示 `"Error"` 后按数字或运算符会直接拼接

如果 `9/0=` 把输入框改成了 `"Error"`，而数字分支和运算符分支都没有检查 `"Error"`，接着按 `5` 会拼成 `"Error5"`，按 `+` 会拼成 `"Error+"`。因此运算符分支要加 `edit->text() != "Error"` 拦截，数字分支要在追加前先 `edit->clear()`。

### 3. 负数结果再做减法，`split("-")` 会把表达式拆成 3 段

刚开始写计算器时，最直觉的拆分写法是 `edit->text().split(op)`。对于 `12+36` 没问题，但试一下 `3-5=` 得到 `-2`，再接着按 `-1=`，输入框里的文本就变成了 `"-2-1"`。

此时如果调用 `split("-")`，开头的负号也会被当成分隔符切开，得到 `["", "2", "1"]` 共 3 个元素，直接破坏“左右两个操作数”的假设。改成从下标 `1` 开始查找运算符 `expr.indexOf(op, 1)`，再用 `left(pos)` 和 `mid(pos + 1)` 截取左右两边，就能天然避开首字符的负号。

```sketch title="处理负数减法 -2-1 时，split 与 indexOf(op, 1) 的切分差异" note="从下标 1 起找运算符，首字符的负号被保留在左操作数中。"
<svg viewBox="0 0 704 186">
  <rect class="panel" x="0" y="0" width="340" height="186" rx="12"/>
  <text class="caps" x="20" y="26">SPLIT("-")（易出错）</text>
  <g class="node plain"><rect x="20" y="46" width="112" height="32" rx="4"/><text class="mid mono" x="76" y="62">"-2-1"</text></g>
  <g class="node clay"><rect x="170" y="46" width="44" height="32" rx="4"/><text class="mid mono" x="192" y="62">""</text></g>
  <g class="node plain"><rect x="222" y="46" width="44" height="32" rx="4"/><text class="mid mono" x="244" y="62">"2"</text></g>
  <g class="node plain"><rect x="274" y="46" width="44" height="32" rx="4"/><text class="mid mono" x="296" y="62">"1"</text></g>
  <path class="edge hot" d="M132 62 H166" marker-end="url(#arrow)"/>
  <text class="small accent" x="20" y="114">切出 3 段，parts.size() != 2</text>
  <text class="small mute" x="20" y="138">开头的负号 '-' 被误当成减号切开</text>
  <text class="small mute" x="20" y="160">结果：按下 '=' 毫无反应</text>

  <rect class="panel" x="364" y="0" width="340" height="186" rx="12"/>
  <text class="caps" x="384" y="26">INDEXOF(OP, 1)（正确）</text>
  <g class="node plain"><rect x="384" y="46" width="112" height="32" rx="4"/><text class="mid mono" x="440" y="62">"-2-1"</text></g>
  <g class="node teal"><rect x="534" y="46" width="70" height="32" rx="4"/><text class="mid mono" x="569" y="62">"-2"</text></g>
  <g class="node teal"><rect x="614" y="46" width="70" height="32" rx="4"/><text class="mid mono" x="649" y="62">"1"</text></g>
  <path class="edge" d="M496 62 H530" marker-end="url(#arrow)"/>
  <text class="small ink" x="384" y="114">pos = 2，left(2) 得 "-2"，mid(3) 得 "1"</text>
  <text class="small mute" x="384" y="138">下标 0 的负号被跳过，保留为左操作数符号</text>
  <text class="small mute" x="384" y="160">结果：准确算出 -2 - 1 = -3</text>
</svg>
<svg viewBox="0 0 340 284">
  <rect class="panel" x="0" y="0" width="340" height="132" rx="12"/>
  <text class="caps" x="16" y="24">SPLIT("-")（易出错）</text>
  <g class="node plain"><rect x="16" y="40" width="84" height="30" rx="4"/><text class="mid mono" x="58" y="55">"-2-1"</text></g>
  <g class="node clay"><rect x="132" y="40" width="56" height="30" rx="4"/><text class="mid mono" x="160" y="55">""</text></g>
  <g class="node plain"><rect x="196" y="40" width="56" height="30" rx="4"/><text class="mid mono" x="224" y="55">"2"</text></g>
  <g class="node plain"><rect x="260" y="40" width="60" height="30" rx="4"/><text class="mid mono" x="290" y="55">"1"</text></g>
  <path class="edge hot" d="M100 55 H128" marker-end="url(#arrow)"/>
  <text class="small accent" x="16" y="96">首字符负号被切开，得到 3 段导致失效</text>
  <text class="small mute" x="16" y="116">命中 parts.size() != 2 直接返回</text>

  <rect class="panel" x="0" y="148" width="340" height="136" rx="12"/>
  <text class="caps" x="16" y="172">INDEXOF(OP, 1)（正确）</text>
  <g class="node plain"><rect x="16" y="188" width="84" height="30" rx="4"/><text class="mid mono" x="58" y="203">"-2-1"</text></g>
  <g class="node teal"><rect x="132" y="188" width="88" height="30" rx="4"/><text class="mid mono" x="176" y="203">a = "-2"</text></g>
  <g class="node teal"><rect x="230" y="188" width="90" height="30" rx="4"/><text class="mid mono" x="275" y="203">b = "1"</text></g>
  <path class="edge" d="M100 203 H128" marker-end="url(#arrow)"/>
  <text class="small ink" x="16" y="244">跳过下标 0，精准定位中间的 '-'</text>
  <text class="small mute" x="16" y="264">正确算出 -2 - 1 = -3</text>
</svg>
```

### 4. 不要在头文件的类声明里直接 `new` 子控件

如果在 `mainwindow.h` 里直接写成 `QLineEdit *edit = new QLineEdit(this);`，这句成员初始化会抢在 `ui->setupUi(this)` 之前执行，且迫使头文件引入完整的 `<QLineEdit>` 头文件。规范做法是头文件中只写前置声明 `class QLineEdit;` 和 `QLineEdit *edit = nullptr;`，把真正的 `edit = new QLineEdit(this);` 放到 `mainwindow.cpp` 构造函数的 `ui->setupUi(this);` 之后（并注意不要再在前面多写一次 `QLineEdit *` 遮蔽成员变量）。

## 四、验收自测清单

写完简易计算器后，按下面六组输入依次点击一遍，全部通过就说明基础逻辑和边界状态已经站稳了：

```data title="简易计算器 6 组基础与边界测试用例" note="重点验证清零后空输入、除零恢复、负数连算与算完后连续操作。"
按键序列 | 期望显示 | 验证要点
12+36= | 48 | 多位数基本四则运算
C 然后直接按 + | 保持空白 | 空输入框不能先输入运算符
9/0= 然后按 5 | 先显示 Error，再变为 5 | 除零保护与错误态自动清理
3-5= 然后按 -1= | 先显示 -2，再变为 -3 | 负数结果继续减法（indexOf 避开首负号）
12+36= 然后按 +10= | 先显示 48，再变为 58 | 基于结果连续运算（运算符分支复位 isFinished）
12+36= 然后按 5 | 先显示 48，再变为 5 | 算完后按数字开启新一轮输入
```

通过这个小项目，把 `QGridLayout` 排版、数组循环复用单槽、以及字符串表达式与状态标志的边界处理串成了一条完整的闭环，后续再扩展小数点、退格键或混合运算时也会有很清楚的立足点。
