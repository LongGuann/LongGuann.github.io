---
title: "Qt 6 串口通信基础教程：参数配置、异步收发、消息盒子与 HEX 虚拟联调"
description: "从零构建一个 Qt 6 串口通信上位机，系统梳理串口五大参数与 CMake 模块接入、QComboBox 枚举绑定、QMessageBox 防御弹窗与 UI 状态联动、现代 readyRead 异步收发、HEX 十六进制编解码与校验，以及 Linux 下用 socat 搭建虚拟串口无硬件联调的完整方法。"
date: 2026-12-21
tag: "Qt"
tags:
  - "Qt"
  - "C++"
  - "SerialPort"
  - "Linux"
---

用 Qt 6 写一个能发能收的串口通信上位机，是嵌入式与桌面开发最常见的入门实战。表面上看，整个程序只有枚举端口、配置参数、打开读写三步，但第一次从零搭建时，往往会同时撞上一连串典型问题：

- `CMakeLists.txt` 忘了引入 `SerialPort` 模块或链接语句里多了符号，直接编译失败。
- 照着旧资料用 `SIGNAL(readyRead())` 和 `SLOT(recvSerialMsg())` 连接接收槽函数，编译通过却死活收不到数据。
- 还没打开串口就点击发送按钮毫无提示，或者打开失败后把参数下拉框错手禁用了导致没法换端口重试。
- 加上十六进制收发功能后，调用 `QByteArray::fromHex` 或 `toHex` 却出现类型报错，甚至明明调用了却看不到转换效果。
- 手头暂时没有单片机和 USB 转串口模块，写完程序根本无从验证收发是否正确。

这些问题背后的共同根源在于：**串口上位机不是几句孤立 API 的拼凑，而是一条围绕异步字节流运转的状态机管道**——从模块链接、枚举参数绑定、设备开关与 UI 禁用联动、异常弹窗防御，到文本/HEX 字节编解码，每一环都必须严丝合缝。

下面按六个步骤，把这套 Qt 6 串口上位机从基础概念到无硬件虚拟联调完整走通：

1. **理清串口五大参数与 CMake 模块接入**：掌握波特率、数据位、停止位、校验位和流控的作用，正确配置 `Qt6::SerialPort`。
2. **扫描串口并给下拉框绑定枚举值**：用 `QSerialPortInfo::availablePorts()` 获取设备，利用 `QComboBox::addItem(text, userData)` 省去冗长的字符串分支。
3. **打通打开关闭、UI 状态联动与 `QMessageBox` 防御**：掌握 `open(QIODevice::ReadWrite)` 顺序、`setEnabled` 返回 `void` 的常见误区，以及四种静态消息盒子的适用场景。
4. **用现代信号槽实现异步收发**：解释为什么串口接收必须绑定 `readyRead`、旧版 `SLOT` 宏为何会在无 `slots:` 声明时运行时失效，以及 `append` 与 `insertPlainText` 的换行差异。
5. **实现 HEX 十六进制收发与格式校验**：分清成员函数 `toHex(' ')` 与静态函数 `fromHex()` 的用法，避免返回值丢弃和非法输入静默跳过两个高频陷阱。
6. **在 Linux 下用 `socat` 搭建虚拟串口联调**：无需任何硬件设备，用一条命令创建互通串口对，验证文本与 HEX 双向通信，并附上常见排错速查清单。

## 一、串口基础参数与 Qt 6 CMake 接入

串口（Serial Port）通过单根发送线（TX）和单根接收线（RX）按位依次传输数据，常见的工作模式分为两类：

- **全双工**：TX 和 RX 线路独立，通信双方可以同时发送和接收，现代嵌入式调试串口几乎都是全双工。
- **半双工**：共用同一条数据链路，同一时刻只能发或只能收（例如 RS-485 总线）。

要让通信双方正确还原出每一个字节，两端的串口参数必须完全一致：

```data title="串口通信五大核心参数说明" note="工业与单片机开发中最经典的默认组合记作 115200-8-N-1，即波特率 115200、8 位数据位、无校验、1 位停止位。"
参数 | 含义 | 常见取值 | 核心作用
波特率 | 每秒传输的比特位数 | 9600、115200 | 决定传输速率，双方必须一致
数据位 | 每个数据帧携带的有效位数 | 5、6、7、8 | 决定单帧数据长度，通常为 8 位
校验位 | 帧尾附加的奇偶检测位 | 无校验、奇校验、偶校验 | 检测传输过程中的单比特翻转
停止位 | 标识一帧数据结束的电平长度 | 1、1.5、2 | 同步帧边界，通常为 1 位
流控 | 通知对方暂停或恢复发送 | 无流控、硬件流控、软件流控 | 防止接收缓冲区溢出丢包
```

在 Qt 6 中，串口能力封装在独立的 `SerialPort` 模块中，主要包含两个类：`QSerialPortInfo` 负责查询系统里的串口列表，`QSerialPort` 负责参数配置与数据读写。使用前需要在 `CMakeLists.txt` 中显式查找并链接该模块：

```cmake
find_package(Qt6 6.5 REQUIRED COMPONENTS Core Widgets SerialPort)

target_link_libraries(Serial_communication
    PRIVATE
        Qt::Core
        Qt::Widgets
        Qt::SerialPort
)
```

如果安装 Qt 6 时没有勾选 `Qt Serial Port` 组件，运行 Qt 安装目录下的 `MaintenanceTool` 补装即可。写 `target_link_libraries` 时注意不要在目标名末尾加多余分号，保持与 `Qt::Core`、`Qt::Widgets` 一致的写法最稳妥。

## 二、枚举端口与 QComboBox 的枚举绑定技巧

接入模块后，第一步是在窗口初始化时把系统中可用的串口和配置项填进界面下拉框。

枚举可用串口只需调用静态方法 `QSerialPortInfo::availablePorts()`，遍历结果把 `portName()` 填入端口下拉框即可：

```cpp
QList<QSerialPortInfo> portList = QSerialPortInfo::availablePorts();
for (const QSerialPortInfo &info : portList) {
    ui->comboBox_port->addItem(info.portName());
}
```

接下来配置波特率、数据位、停止位和校验位下拉框时，很多入门教程只往 `QComboBox` 里塞显示文本，等点击“连接串口”时再写一大串 `if / else if` 把 `"无校验"` 翻译回 `QSerialPort::NoParity`。

更简洁且不易出错的 Qt 写法，是利用 `addItem(text, userData)` 的第二个参数，**直接把枚举值绑定在下拉项内部**：

```cpp
// 波特率
ui->comboBox_baud->addItem("9600",   QSerialPort::Baud9600);
ui->comboBox_baud->addItem("115200", QSerialPort::Baud115200);
ui->comboBox_baud->setCurrentText("115200");

// 数据位
ui->comboBox_data->addItem("5", QSerialPort::Data5);
ui->comboBox_data->addItem("6", QSerialPort::Data6);
ui->comboBox_data->addItem("7", QSerialPort::Data7);
ui->comboBox_data->addItem("8", QSerialPort::Data8);
ui->comboBox_data->setCurrentText("8");

// 停止位
ui->comboBox_stop->addItem("1",   QSerialPort::OneStop);
ui->comboBox_stop->addItem("1.5", QSerialPort::OneAndHalfStop);
ui->comboBox_stop->addItem("2",   QSerialPort::TwoStop);

// 校验位
ui->comboBox_pard->addItem("无校验", QSerialPort::NoParity);
ui->comboBox_pard->addItem("奇校验", QSerialPort::OddParity);
ui->comboBox_pard->addItem("偶校验", QSerialPort::EvenParity);
```

到了打开串口时，只需要用 `currentData().value<枚举类型>()` 直接取出枚举并传给 `QSerialPort`，完全不需要手写字符串判断：

```cpp
serial_port->setPortName(ui->comboBox_port->currentText());
serial_port->setBaudRate(ui->comboBox_baud->currentData().value<QSerialPort::BaudRate>());
serial_port->setDataBits(ui->comboBox_data->currentData().value<QSerialPort::DataBits>());
serial_port->setStopBits(ui->comboBox_stop->currentData().value<QSerialPort::StopBits>());
serial_port->setParity(ui->comboBox_pard->currentData().value<QSerialPort::Parity>());
serial_port->setFlowControl(QSerialPort::NoFlowControl);
```

注意端口号这一行调用的是 `setPortName(QString)`，而 `setPort(...)` 接收的是 `QSerialPortInfo` 对象。从下拉框拿字符串时用 `setPortName` 更直接。

## 三、开关串口、UI 状态联动与 QMessageBox 防御弹窗

参数配置好之后，点击“连接串口”按钮需要同时承担**打开**和**断开**两种职责，还要在出错时给用户明确提示。仅靠 `qDebug()` 把错误打在控制台里，普通用户完全看不到，这时就该引入 Qt 的标准消息对话框 `QMessageBox`（头文件 `#include <QMessageBox>`）。

`QMessageBox` 提供了四个开箱即用的 `static` 静态方法，不需要 `new` 对象，直接调用即可弹出模态对话框：

```data title="QMessageBox 四种常用静态弹窗与适用场景" note="第一个参数通常传入 this，使弹窗居中覆盖并暂时阻塞主窗口操作。"
静态方法 | 图标语义 | 默认按钮 | 典型使用场景
QMessageBox::information | 信息提示 | Ok | 常规操作完成提示
QMessageBox::warning | 警告提醒 | Ok | 未选串口、未连接就点发送、HEX 格式有误
QMessageBox::critical | 严重错误 | Ok | 串口打开失败（拼接 serial_port->errorString()）
QMessageBox::question | 询问确认 | Yes 和 No | 断开串口、清空重要数据前的二次确认
```

静态方法的完整签名以 `warning` 为例：

```cpp
static QMessageBox::StandardButton warning(
    QWidget *parent,
    const QString &title,
    const QString &text,
    QMessageBox::StandardButtons buttons = QMessageBox::Ok
);
```

它的返回值是用户最终点击的按钮枚举（例如 `QMessageBox::Yes` 或 `QMessageBox::No`），因此 `question` 常配合 `if` 判断决定是否继续执行。

把打开关闭逻辑、错误弹窗与界面状态联动串起来，整个连接按钮的内部流程应当严格按顺序执行：

```sketch title="连接按钮的开关状态机：先配置并尝试打开，确认成功后再锁定参数下拉框" note="关闭分支中用户选 No 时必须提前返回，避免继续向下重复执行打开逻辑。"
<svg viewBox="0 0 704 244">
  <rect class="panel" x="0" y="0" width="704" height="244" rx="12"/>
  <text class="caps" x="20" y="26">ONLINKBTCLICKED 状态流转</text>

  <g class="node clay"><rect x="20" y="96" width="104" height="36" rx="18"/><text class="mid" x="72" y="114">点击连接按钮</text></g>
  <path class="edge" d="M124 114 H160" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="164" y="96" width="112" height="36" rx="4"/><text class="mid" x="220" y="114">isOpen() ?</text></g>

  <path class="edge" d="M220 96 V58 H292" marker-end="url(#arrow)"/>
  <text class="small mute" x="230" y="72">已打开</text>
  <g class="node violet"><rect x="296" y="40" width="146" height="36" rx="4"/><text class="mid" x="369" y="58">question 二次确认</text></g>
  <path class="edge" d="M442 58 H486" marker-end="url(#arrow)"/>
  <text class="small mute" x="450" y="50">选 Yes</text>
  <g class="node teal"><rect x="490" y="40" width="194" height="36" rx="4"/><text class="mid" x="587" y="58">close() + 恢复下拉框</text></g>

  <path class="edge" d="M220 132 V168 H292" marker-end="url(#arrow)"/>
  <text class="small mute" x="230" y="158">未打开</text>
  <g class="node plain"><rect x="296" y="150" width="146" height="36" rx="4"/><text class="mid" x="369" y="168">设参数 + open(RW)</text></g>

  <path class="edge" d="M442 168 H464 V136 H486" marker-end="url(#arrow)"/>
  <text class="small mute" x="454" y="128">成功</text>
  <g class="node teal"><rect x="490" y="118" width="194" height="36" rx="4"/><text class="mid" x="587" y="136">禁用下拉框 + 改“断开”</text></g>

  <path class="edge hot" d="M442 168 H464 V200 H486" marker-end="url(#arrow)"/>
  <text class="small accent" x="454" y="214">失败</text>
  <g class="node clay"><rect x="490" y="182" width="194" height="36" rx="4"/><text class="mid" x="587" y="200">critical + 保持可编辑</text></g>
</svg>
<svg viewBox="0 0 340 374">
  <rect class="panel" x="0" y="0" width="340" height="374" rx="12"/>
  <text class="caps" x="16" y="24">连接按钮状态流转</text>

  <g class="node blue"><rect x="70" y="38" width="200" height="34" rx="4"/><text class="mid" x="170" y="55">点击按钮：检查 isOpen()</text></g>

  <path class="edge" d="M110 72 V102" marker-end="url(#arrow)"/>
  <text class="small mute" x="56" y="92">已打开</text>
  <g class="node violet"><rect x="16" y="106" width="152" height="52" rx="4"/><text class="mid" x="92" y="124">question 确认</text><text class="small mid" x="92" y="144">选 No 直接 return</text></g>
  <path class="edge" d="M92 158 V186" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="16" y="190" width="152" height="44" rx="4"/><text class="mid" x="92" y="206">close()</text><text class="small mid" x="92" y="224">恢复 5 个下拉框</text></g>

  <path class="edge" d="M230 72 V102" marker-end="url(#arrow)"/>
  <text class="small mute" x="238" y="92">未打开</text>
  <g class="node plain"><rect x="180" y="106" width="144" height="52" rx="4"/><text class="mid" x="252" y="124">配置五大参数</text><text class="small mid" x="252" y="144">open(ReadWrite)</text></g>
  <path class="edge" d="M252 158 V186" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="180" y="190" width="144" height="44" rx="4"/><text class="mid" x="252" y="206">打开成功</text><text class="small mid" x="252" y="224">禁用下拉框</text></g>

  <path class="edge hot" d="M252 234 V264" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="16" y="268" width="308" height="48" rx="4"/><text class="mid" x="170" y="286">打开失败：弹 critical(errorString())</text><text class="small mid" x="170" y="304">保持下拉框可用，方便用户换端口重试</text></g>
  <text class="small mute" x="16" y="346">提示：setEnabled 返回 void，必须在 open 成功后单独调用。</text>
</svg>
```

实现这一步时有三个非常容易犯的错误，值得单独点出：

1. **`open()` 必须传入打开模式，且失败判断要取反**：`serial_port->open(QIODevice::ReadWrite)` 返回 `bool`。如果误写成 `if (serial_port->isOpen()) { /* 报错 */ }`，判断逻辑就完全反了；正确写法是 `if (!serial_port->open(QIODevice::ReadWrite))`，并在弹窗里拼接 `serial_port->errorString()` 查看底层错误原因（例如 Linux 下的 `Permission denied`）。
2. **`setEnabled(false)` 返回 `void`，不能嵌进参数设置里**：像 `serial_port->setPortName(ui->comboBox_port->setEnabled(false))` 这样的写法会直接报类型不匹配错误（`void` 无法转为 `const QString &`）。读取参数和禁用控件属于两个不同阶段，而且**禁用必须在 `open()` 成功之后执行**，否则打开失败时下拉框被锁死，用户无法切换其他端口。
3. **抽取辅助函数并省掉多余的 `if`**：五个下拉框的启用和禁用可以收进一个 `void MainWindow::setPortConfigEnable(bool enable)`，函数体只需 5 行直接透传 `enable` 即可，无需分写 `if (enable == true)` 和 `if (enable == false)` 两套重复代码：

```cpp
void MainWindow::setPortConfigEnable(bool enable) {
    ui->comboBox_port->setEnabled(enable);
    ui->comboBox_baud->setEnabled(enable);
    ui->comboBox_data->setEnabled(enable);
    ui->comboBox_stop->setEnabled(enable);
    ui->comboBox_pard->setEnabled(enable);
}
```

## 四、现代信号槽与异步收发机制

串口打开后就可以进行数据收发了。这里有一个新手必须建立的底层认知：**发送可以随时主动 `write()`，但接收绝不能在主线程里死等 `read()`**，而必须走 Qt 的异步信号槽机制。

因为外部设备什么时候发数据过来是不可预测的。如果直接在按钮槽或主线程循环里阻塞等待读取，界面会立刻卡死无响应。正确的做法是将 `QSerialPort::readyRead` 信号连接到自定义接收槽函数：当内核缓冲区收到串口字节时，Qt 事件循环自动触发 `readyRead()`，槽函数再去调用 `readAll()` 取走数据。

连接信号时，务必使用 Qt 5/6 推荐的**成员函数指针语法**，而不要再沿用旧版字符串宏：

```cpp
// 旧写法（不推荐）：运行时按字符串查槽，若头文件中未写 slots: 会直接连接失败
connect(serial_port, SIGNAL(readyRead()), this, SLOT(recvSerialMsg()));

// 现代写法（推荐）：编译期类型检查，普通成员函数和 Lambda 都能直接当槽
connect(serial_port, &QSerialPort::readyRead, this, &MainWindow::recvSerialMsg);
```

```sketch title="旧版 SIGNAL/SLOT 宏与现代函数指针连接方式的本质区别" note="现代连接语法不强制要求在头文件中声明 slots: 区域，且在编译期即可拦截拼写或签名错误。"
<svg viewBox="0 0 704 176">
  <rect class="panel" x="0" y="0" width="340" height="176" rx="12"/>
  <text class="caps" x="20" y="26">旧写法：SIGNAL / SLOT 宏</text>
  <g class="node plain"><rect x="20" y="42" width="300" height="34" rx="4"/><text class="mono mid" x="170" y="59">SIGNAL(readyRead()) / SLOT(...)</text></g>
  <path class="edge hot" d="M170 76 V100" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="20" y="104" width="300" height="52" rx="4"/><text class="mid" x="170" y="122">运行期按字符串查找元对象</text><text class="small mid" x="170" y="142">漏写 slots: 时编译通过但运行时静默失效</text></g>

  <rect class="panel" x="364" y="0" width="340" height="176" rx="12"/>
  <text class="caps" x="384" y="26">现代写法：函数指针语法</text>
  <g class="node blue"><rect x="384" y="42" width="300" height="34" rx="4"/><text class="mono mid" x="534" y="59">&amp;QSerialPort::readyRead</text></g>
  <path class="edge" d="M534 76 V100" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="384" y="104" width="300" height="52" rx="4"/><text class="mid" x="534" y="122">编译期静态类型检查</text><text class="small mid" x="534" y="142">支持普通成员函数与 Lambda，拼错直接报错</text></g>
</svg>
<svg viewBox="0 0 340 278">
  <rect class="panel" x="0" y="0" width="340" height="130" rx="12"/>
  <text class="caps" x="16" y="24">旧写法：SIGNAL / SLOT 宏</text>
  <g class="node plain"><rect x="16" y="38" width="308" height="32" rx="4"/><text class="mono mid" x="170" y="54">SLOT(recvSerialMsg())</text></g>
  <g class="node clay"><rect x="16" y="78" width="308" height="38" rx="4"/><text class="small mid" x="170" y="97">运行期字符串匹配，漏写 slots: 直接失效</text></g>

  <rect class="panel" x="0" y="146" width="340" height="132" rx="12"/>
  <text class="caps" x="16" y="170">现代写法：函数指针</text>
  <g class="node blue"><rect x="16" y="184" width="308" height="32" rx="4"/><text class="mono mid" x="170" y="200">&amp;QSerialPort::readyRead</text></g>
  <g class="node teal"><rect x="16" y="224" width="308" height="40" rx="4"/><text class="small mid" x="170" y="244">编译期检查，普通成员函数与 Lambda 均可用</text></g>
</svg>
```

在编写发送和接收槽函数时，还要兼顾两个细节：

- **发送前先做防御检查**：点击“发送数据”时，先判断 `serial_port->isOpen()`；未打开时用 `QMessageBox::warning` 提示并 `return`，打开后若输入框 `toPlainText()` 为空也直接返回，避免写入空载荷。
- **接收区显示注意编码与分包换行**：`serial_port->readAll()` 返回 `QByteArray`，显式用 `QString::fromUtf8(recv_msg)` 转成字符串比隐式转换更规范。另外，`QTextBrowser::append()` 每次调用都会**自动插入一个换行符**；如果硬件发来的一句话被底层驱动拆成两次 `readyRead` 到达，`append()` 会把它强行截成两行。若希望严格按原始字节流连续拼接，可改为先移动光标再插入文本：

```cpp
ui->recv_textBrowser->moveCursor(QTextCursor::End);
ui->recv_textBrowser->insertPlainText(text);
```

## 五、HEX 十六进制收发：编解码 API 与两个高频陷阱

文本模式适合人类阅读的 ASCII 日志，但单片机与传感器通信大量采用二进制协议帧（例如 `0xAA 0x55 0x01`）。如果把这些字节按 UTF-8 显示，界面上只会看到乱码；反过来，在文本模式下往输入框敲 `"AA 55"`，发出去的是 5 个 ASCII 字符（`0x41 0x41 0x20 0x35 0x35`），而不是真正的 2 个字节 `0xAA 0x55`。

因此串口助手通常会配两个复选框：`HEX显示` 与 `HEX发送`。Qt 的 `QByteArray` 已经内置了双向转换方法，但调用形式和返回值各有讲究：

```sketch title="串口发送与接收在文本模式和 HEX 模式下的字节流转换管道" note="发送链路把 QString 转为原始字节写入串口；接收链路把串口原始字节格式化为 QString 显示。"
<svg viewBox="0 0 704 226">
  <rect class="panel" x="0" y="0" width="704" height="106" rx="12"/>
  <text class="caps" x="20" y="24">SEND PIPELINE（HEX 发送）</text>
  <g class="node plain"><rect x="20" y="42" width="128" height="36" rx="4"/><text class="mid" x="84" y="60">"AA 55 01"</text></g>
  <path class="edge" d="M148 60 H176" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="180" y="42" width="150" height="36" rx="4"/><text class="mid" x="255" y="60">去空白 + 格式校验</text></g>
  <path class="edge" d="M330 60 H358" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="362" y="42" width="166" height="36" rx="4"/><text class="mono mid" x="445" y="60">fromHex(toLatin1())</text></g>
  <path class="edge" d="M528 60 H556" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="560" y="42" width="124" height="36" rx="4"/><text class="mid" x="622" y="60">write(3 字节)</text></g>
  <text class="small mute" x="20" y="96">注意：fromHex() 是静态函数，参数必须是 QByteArray，返回值必须传给 write()。</text>

  <rect class="panel" x="0" y="120" width="704" height="106" rx="12"/>
  <text class="caps" x="20" y="144">RECV PIPELINE（HEX 显示）</text>
  <g class="node teal"><rect x="20" y="162" width="136" height="36" rx="4"/><text class="mid" x="88" y="180">readAll() 3 字节</text></g>
  <path class="edge" d="M156 180 H188" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="192" y="162" width="212" height="36" rx="4"/><text class="mono mid" x="298" y="180">recv_msg.toHex(' ').toUpper()</text></g>
  <path class="edge" d="M404 180 H436" marker-end="url(#arrow)"/>
  <g class="node violet"><rect x="440" y="162" width="114" height="36" rx="4"/><text class="mid" x="497" y="180">转 QString</text></g>
  <path class="edge" d="M554 180 H582" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="586" y="162" width="98" height="36" rx="4"/><text class="mid" x="635" y="180">"AA 55 01"</text></g>
  <text class="small mute" x="20" y="216">注意：toHex(' ') 是成员函数且单引号传分隔符，返回值必须重新接收，不会原地修改对象。</text>
</svg>
<svg viewBox="0 0 340 318">
  <rect class="panel" x="0" y="0" width="340" height="152" rx="12"/>
  <text class="caps" x="16" y="24">HEX 发送管道</text>
  <g class="node plain"><rect x="16" y="38" width="136" height="34" rx="4"/><text class="mid" x="84" y="55">"AA 55 01"</text></g>
  <path class="edge" d="M152 55 H180" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="184" y="38" width="140" height="34" rx="4"/><text class="mid" x="254" y="55">去空白 + 校验</text></g>
  <path class="edge" d="M254 72 V96" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="16" y="100" width="176" height="34" rx="4"/><text class="mono mid" x="104" y="117">fromHex(toLatin1())</text></g>
  <path class="edge" d="M192 117 H216" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="220" y="100" width="104" height="34" rx="4"/><text class="mid" x="272" y="117">write()</text></g>

  <rect class="panel" x="0" y="166" width="340" height="152" rx="12"/>
  <text class="caps" x="16" y="190">HEX 显示管道</text>
  <g class="node teal"><rect x="16" y="204" width="136" height="34" rx="4"/><text class="mid" x="84" y="221">readAll() 字节</text></g>
  <path class="edge" d="M152 221 H180" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="184" y="204" width="140" height="34" rx="4"/><text class="mono mid" x="254" y="221">.toHex(' ')</text></g>
  <path class="edge" d="M254 238 V262" marker-end="url(#arrow)"/>
  <g class="node violet"><rect x="16" y="266" width="160" height="34" rx="4"/><text class="mid" x="96" y="283">.toUpper() 转串</text></g>
  <path class="edge" d="M176 283 H204" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="208" y="266" width="116" height="34" rx="4"/><text class="mid" x="266" y="283">"AA 55 01"</text></g>
</svg>
```

动手写这部分代码时，有四个非常容易踩中的语法与逻辑细节：

1. **分清成员函数与静态函数**：`toHex(' ')` 是普通成员函数，必须通过变量调用（`recv_msg.toHex(' ')`），且分隔符是单引号 `char`；`QByteArray::fromHex(...)` 是静态函数，用类名加 `::` 调用，参数类型必须是 `QByteArray`（需要先对 `QString` 调用 `.toLatin1()` 或 `.toUtf8()`）。
2. **不要丢弃返回值**：`recv_msg.toHex(' ').toUpper()` 不会原地修改 `recv_msg`，而是返回一个新的 `QByteArray`，必须写 `QString text = QString::fromLatin1(recv_msg.toHex(' ').toUpper());` 接住结果；同理，发送端也要把 `QByteArray::fromHex(...)` 的结果传给 `serial_port->write(...)`。
3. **补上 HEX 输入合法性校验**：`QByteArray::fromHex()` 默认非常宽容，遇到非法字符（例如 `"AA ZZ 01"` 中的 `ZZ`）或奇数位（例如 `"AA 5"`）不会报错，而是静默忽略或错位拼接。发送前应先清除空白字符，再检查长度是否为偶数且仅包含 `0-9`、`a-f`、`A-F`：

```cpp
// 需要 #include <QRegularExpression>
QString hex_str = in_msg;
hex_str.remove(QRegularExpression("\\s+"));

static const QRegularExpression hexRe("^[0-9a-fA-F]+$");
if (hex_str.isEmpty() || hex_str.length() % 2 != 0 || !hexRe.match(hex_str).hasMatch()) {
    QMessageBox::warning(this, "格式错误", "请输入偶数位合法十六进制字符（0-9、A-F）。");
    return;
}

serial_port->write(QByteArray::fromHex(hex_str.toLatin1()));
```

4. **连续 HEX 显示补尾部空格**：使用 `insertPlainText` 逐包追加 HEX 字符串时，在每包末尾额外加一个 `" "`，可以避免前一包结尾的 `FF` 与下一包开头的 `AA` 粘连成 `FFAA`。

## 六、无硬件联调：在 Linux 下用 socat 创建虚拟串口

写完代码后，哪怕桌面上没有单片机或 USB 转 TTL 模块，在 Linux 下也能用 `socat` 一键建立一对互通的虚拟串口完成全流程测试。

打开一个终端并保持运行：

```bash
socat -d -d pty,raw,echo=0,link=/tmp/vtty0 pty,raw,echo=0,link=/tmp/vtty1
```

其中 `pty` 表示创建一对伪终端，`raw,echo=0` 关闭行缓冲和本地回显，防止发出的数据弹回给自己；`link=/tmp/vtty0` 和 `/tmp/vtty1` 将动态分配的 `/dev/pts/N` 固定为便于记忆的路径。

```sketch title="利用 socat 搭建双端互通的 Linux 虚拟串口测试链路" note="窗口 A 写入 /tmp/vtty0 的原始字节会立即经由 socat 转发到 /tmp/vtty1，触发窗口 B 的 readyRead 信号。"
<svg viewBox="0 0 704 166">
  <rect class="panel" x="0" y="0" width="704" height="166" rx="12"/>
  <text class="caps" x="20" y="26">LINUX SOCAT 虚拟串口联调架构</text>

  <g class="node blue"><rect x="20" y="52" width="144" height="58" rx="6"/><text class="b mid" x="92" y="72">Qt 串口窗口 A</text><text class="small mid" x="92" y="94">打开 /tmp/vtty0</text></g>
  <path class="edge" d="M164 72 H224" marker-end="url(#arrow)"/>
  <path class="edge dash" d="M228 92 H168" marker-end="url(#arrow)"/>

  <g class="node orange"><rect x="228" y="48" width="248" height="66" rx="6"/><text class="b mid" x="352" y="70">socat 伪终端转发进程</text><text class="mono mid" x="352" y="94">pty,raw,echo=0</text></g>

  <path class="edge" d="M476 72 H536" marker-end="url(#arrow)"/>
  <path class="edge dash" d="M540 92 H480" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="540" y="52" width="144" height="58" rx="6"/><text class="b mid" x="612" y="72">窗口 B 或终端</text><text class="small mid" x="612" y="94">打开 /tmp/vtty1</text></g>

  <text class="small mute" x="20" y="144">提示：Linux 下 availablePorts() 不扫描伪终端，可开启 comboBox_port-&gt;setEditable(true) 手动输入路径。</text>
</svg>
<svg viewBox="0 0 340 248">
  <rect class="panel" x="0" y="0" width="340" height="248" rx="12"/>
  <text class="caps" x="16" y="24">socat 虚拟串口联调</text>

  <g class="node blue"><rect x="40" y="38" width="260" height="42" rx="6"/><text class="mid" x="170" y="59">Qt 窗口 A（/tmp/vtty0）</text></g>
  <path class="edge" d="M170 80 V104" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="40" y="108" width="260" height="44" rx="6"/><text class="mid" x="170" y="130">socat（pty,raw,echo=0）</text></g>
  <path class="edge" d="M170 152 V176" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="40" y="180" width="260" height="42" rx="6"/><text class="mid" x="170" y="201">Qt 窗口 B 或终端（/tmp/vtty1）</text></g>
</svg>
```

在 Linux 上测试 `socat` 时需要注意一个小特性：`QSerialPortInfo::availablePorts()` 底层扫描 `/sys/class/tty` 硬件目录，默认不会列出伪终端路径。在构造函数里加上 `ui->comboBox_port->setEditable(true);`（或测试期临时 `addItem("/tmp/vtty0")` 和 `"/tmp/vtty1"`），即可直接打开。

联调时有两种验证方式：

- **双窗口互发**：同时启动两个上位机进程，一个连 `/tmp/vtty0`，一个连 `/tmp/vtty1`。一侧勾选 HEX 发送并输入 `AA 55 01`，另一侧勾选 HEX 显示，即可直观看到 `AA 55 01`；取消 HEX 显示则可以看到原字节按文本解码后的差异。
- **单窗口配终端注入**：Qt 连 `/tmp/vtty0`，在另一个终端直接向 `/tmp/vtty1` 写入原始字节或文本：

```bash
# 向 Qt 窗口发送 3 个真实十六进制字节
printf '\xAA\x55\x01' > /tmp/vtty1

# 向 Qt 窗口发送纯文本
printf 'Hello Qt6' > /tmp/vtty1
```

如果连接真实 USB 转串口硬件（如 `/dev/ttyUSB0`）时遇到 `Permission denied`，说明当前 Linux 用户不在串口设备组中，把用户加入 `dialout`（Ubuntu/Debian）或 `uucp`（Arch）组并重新登录即可。

## 七、验收清单与排错自测

把全文六步串起来，在提交一个串口上位机之前，可以按以下清单逐项核对：

1. **连接与状态闭环**：未选串口弹 `warning`，打开失败弹 `critical` 并附带 `errorString()`，打开成功后禁用 5 个配置下拉框，断开时通过 `question` 确认并恢复下拉框。
2. **发送防御闭环**：未打开串口点击发送弹 `warning`，空文本直接返回，HEX 发送前先剔除空白并校验偶数位与字符集。
3. **接收与编码闭环**：使用 `&QSerialPort::readyRead` 现代语法连接槽函数，HEX 显示记得接住 `toHex(' ').toUpper()` 的返回值，避免原地修改错觉。
4. **虚拟联调验证**：通过 `socat` 验证文本互发、HEX 互发、非法 HEX 拦截与反复开关连接均无异常。

回顾开篇提到的五个常见卡点，它们并非彼此无关的琐碎报错，而是分别落在“模块接入、枚举绑定、状态机联动、异步编解码、联调验证”这五个连续环节上。把这条管道逐环理顺，一个结构稳健的 Qt 6 串口通信上位机基础骨架也就搭起来了。
