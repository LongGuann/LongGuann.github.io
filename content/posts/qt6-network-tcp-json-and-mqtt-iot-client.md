---
title: "Qt 6 网络通信进阶：从 TCP 字节流收发、JSON 数据封装到 MQTT 物联网接入"
description: "沿着传输层到物联网应用层的演进脉络，结合 Qt 6 工程实战拆解 QTcpServer 与 QTcpSocket 双向通信、QJsonObject 与 QJsonDocument 序列化封装，以及 QMqttClient 接入公网云平台（订阅、发布、状态灯联动与防呆校验）的完整实现。"
date: 2026-12-23
tag: "Qt"
tags:
  - "Qt"
  - "C++"
  - "Network"
  - "MQTT"
  - "JSON"
---

做桌面上位机或物联网控制终端时，网络通信通常要经历三个层次的跨越：先让两台设备通过 TCP 连起来互通文本，再把零散字段打包成结构化的 JSON 报文，最后跨过局域网限制接入公网 MQTT 消息代理实现远程控制。

如果把这三个模块孤立起来背 API，写代码时很容易踩进一连串典型误区：

- 服务端创建了 `QTcpServer`，却误以为数据直接从 `QTcpServer` 里读出来，或者在连接还未建立时点击发送导致空指针崩溃。
- 用 `QJsonDocument::toJson()` 序列化带中文的对象后，直接 `qDebug() << jsonData` 输出，满屏都是转义后的 `\n` 和八进制字节，分不清是编码错了还是打印方式错了。
- 接入 `Qt6::Mqtt` 连接巴法云等公网 Broker 时，刚点下订阅或发布按钮就无声失败，或者断开重连后界面指示灯与底层真实状态脱节。

这三个层次背后的本质一脉相承：**底层 TCP 负责端到端的可靠字节流，中间层 JSON 负责给字节流赋予跨语言的语义结构，上层 MQTT 负责用发布/订阅模型解耦公网中的海量设备**。理解了每一层解决什么问题、又暴露了什么局限，整条 Qt 6 网络开发路径就会连成一条清晰的直线。

全文按五个步骤由浅入深展开：

1. **搭建 TCP 服务端与客户端双向通信**：理清 `QTcpServer`（接待监听）与 `QTcpSocket`（实际读写）的分工，打通连接、显示来源地址和 `readyRead` 异步收发。
2. **剖析裸 TCP 通信的两个现实局限**：说明为什么单靠纯文本与固定 IP 很难撑起复杂业务与多设备互联，引出协议封装与消息代理的必要性。
3. **用 `QJsonObject` 与 `QJsonDocument` 封装结构化数据**：掌握对象、数组、文档三层嵌套构造，`Indented` 与 `Compact` 两种序列化格式取舍，以及 `qDebug().noquote()` 的正确打印姿势。
4. **基于 `QMqttClient` 搭建公网物联网客户端**：完成 CMake 模块接入、MQTT 3.1.1 协议与心跳配置，并实现连接、断开、订阅、取消订阅和发布五项核心操作。
5. **补齐工程健壮性与状态闭环**：结合输入校验、连接状态拦截、状态指示灯联动与 TCP/MQTT 常见排查清单，让程序在异常操作下依然稳定可控。

## 一、TCP 双向通信：理清 `QTcpServer` 与 `QTcpSocket` 的分工

在 Qt 6 中使用 TCP 通信，第一步是在 `CMakeLists.txt` 中查找并链接 `Network` 模块：

```cmake
find_package(Qt6 6.5 REQUIRED COMPONENTS Core Widgets Network)

target_link_libraries(Tcp-Server
    PRIVATE
        Qt::Core
        Qt::Widgets
        Qt6::Network
)
```

很多初学者写 TCP 服务端时容易混淆 `QTcpServer` 和 `QTcpSocket` 的职责。最直观的理解方式是把服务端拆成两个角色：

- **`QTcpServer` 是前台接待**：只负责在指定 IP 和端口上调用 `listen()` 监听新连接。每当有客户端连进来，它会发射 `newConnection()` 信号，并由 `nextPendingConnection()` 交出一个专属的 `QTcpSocket*`。
- **`QTcpSocket` 是实际通话通道**：无论服务端还是客户端，真正的字节读写（`write()` / `readAll()`）、读取对端地址（`peerAddress()` / `peerPort()`）以及监听数据到达（`readyRead()`），全部发生在 `QTcpSocket` 上。

```sketch title="Qt 6 TCP 服务端与客户端的异步握手和字节流收发流程" note="QTcpServer 仅负责监听并生成会话套接字；后续所有双向数据读写均在两端的 QTcpSocket 之间完成。"
<svg viewBox="0 0 704 228">
  <rect class="panel" x="0" y="0" width="336" height="228" rx="12"/>
  <text class="caps" x="20" y="26">TCP SERVER (服务端)</text>
  <g class="node blue"><rect x="20" y="42" width="144" height="36" rx="4"/><text class="mono mid" x="92" y="60">QTcpServer::listen</text></g>
  <path class="edge" d="M164 60 H196" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="200" y="42" width="116" height="36" rx="4"/><text class="small mid" x="258" y="60">newConnection()</text></g>
  <path class="edge" d="M258 78 V108" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="20" y="112" width="296" height="40" rx="4"/><text class="mono mid" x="168" y="126">nextPendingConnection() -&gt; QTcpSocket*</text><text class="small mid" x="168" y="144">获取 peerAddress / peerPort 并绑定 readyRead</text></g>
  <g class="node orange"><rect x="20" y="172" width="296" height="36" rx="4"/><text class="mid" x="168" y="190">write(utf8) 发送 / readAll() 异步接收</text></g>

  <rect class="panel" x="368" y="0" width="336" height="228" rx="12"/>
  <text class="caps" x="388" y="26">TCP CLIENT (客户端)</text>
  <g class="node clay"><rect x="388" y="42" width="296" height="36" rx="18"/><text class="mono mid" x="536" y="60">connectToHost(QHostAddress(ip), port)</text></g>
  <path class="edge" d="M536 78 V108" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="388" y="112" width="296" height="40" rx="4"/><text class="mono mid" x="536" y="126">QTcpSocket::connected()</text><text class="small mid" x="536" y="144">状态变为 ConnectedState，允许发送数据</text></g>
  <g class="node orange"><rect x="388" y="172" width="296" height="36" rx="4"/><text class="mid" x="536" y="190">write(utf8) 发送 / readyRead -&gt; readAll()</text></g>

  <path class="edge dash" d="M316 190 H384" marker-end="url(#arrow)"/>
</svg>
<svg viewBox="0 0 340 294">
  <rect class="panel" x="0" y="0" width="340" height="136" rx="12"/>
  <text class="caps" x="16" y="22">TCP SERVER (服务端)</text>
  <g class="node blue"><rect x="16" y="34" width="308" height="30" rx="4"/><text class="small mid" x="170" y="49">QTcpServer::listen -&gt; 触发 newConnection()</text></g>
  <path class="edge" d="M170 64 V76" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="16" y="80" width="308" height="42" rx="4"/><text class="small b mid" x="170" y="95">nextPendingConnection() 拿到 QTcpSocket*</text><text class="small mid" x="170" y="112">绑定 readyRead，读写全部走该 Socket</text></g>

  <rect class="panel" x="0" y="150" width="340" height="144" rx="12"/>
  <text class="caps" x="16" y="172">TCP CLIENT (客户端)</text>
  <g class="node clay"><rect x="16" y="184" width="308" height="30" rx="15"/><text class="mono mid" x="170" y="199">connectToHost(ip, port)</text></g>
  <path class="edge" d="M170 214 V226" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="16" y="230" width="308" height="46" rx="4"/><text class="small b mid" x="170" y="247">connected() 建立双向字节流通道</text><text class="small mid" x="170" y="264">发送前校验 ConnectedState，接收监听 readyRead</text></g>
</svg>
```

### 1. 服务端核心实现

服务端初始化时只需创建 `QTcpServer`、启动监听并连接 `newConnection` 信号。连接到达后取出新套接字，把客户端的 `IP:Port` 展示到列表，再绑定该套接字的 `readyRead` 信号：

```cpp
tcp_server = new QTcpServer(this);
// 若希望监听本机所有网卡地址，可使用 QHostAddress::Any
tcp_server->listen(QHostAddress::Any, 8888);
connect(tcp_server, &QTcpServer::newConnection, this, &MainWindow::newClientLink);

void MainWindow::newClientLink() {
    tcp_socket = tcp_server->nextPendingConnection();
    connect(tcp_socket, &QTcpSocket::readyRead, this, &MainWindow::recvClientMsg);

    QString ip = tcp_socket->peerAddress().toString();
    quint16 port = tcp_socket->peerPort();
    ui->client_listWidget->addItem(ip + ":" + QString::number(port));
}
```

发送和析构时必须检查 `tcp_socket` 是否已经分配，防止在没有客户端连入时解引用空指针：

```cpp
void MainWindow::onSendbtClicked() {
    if (!tcp_socket) return;
    QString in_msg = ui->send_textEdit->toPlainText();
    tcp_socket->write(in_msg.toUtf8());
}

void MainWindow::recvClientMsg() {
    QByteArray recv_msg = tcp_socket->readAll();
    ui->recv_textBrowser->append(QString::fromUtf8(recv_msg));
}
```

### 2. 客户端核心实现与状态保护

客户端只需要一个 `QTcpSocket`。发起连接时从界面输入框解析目标 IP 与端口；发送数据前，通过 `state() != QAbstractSocket::ConnectedState` 拦截未连接时的误点击：

```cpp
client_socket = new QTcpSocket(this);
connect(client_socket, &QTcpSocket::connected, this, &MainWindow::onConnected);
connect(client_socket, &QTcpSocket::readyRead, this, &MainWindow::recvServerMsg);

void MainWindow::onConnectClicked() {
    QString ip = ui->lineEdit_ip->text().trimmed();
    quint16 port = ui->lineEdit_port->text().toUShort();
    client_socket->connectToHost(QHostAddress(ip), port);
}

void MainWindow::onSendClicked() {
    if (client_socket->state() != QAbstractSocket::ConnectedState) return;
    QString msg = ui->send_textEdit->toPlainText();
    client_socket->write(msg.toUtf8());
}
```

做到这里，两台局域网主机已经可以自由收发 UTF-8 字符串了。但只要往真实工程迈出一步，裸 TCP 文本通信立刻会暴露两个瓶颈：

- **数据没有结构**：一旦同时要传商品名称、价格、多条口味列表和分公司地址，手拼分隔符字符串很快就会难以解析和扩展。
- **拓扑高度耦合**：点对点 TCP 要求客户端知道服务端的固定公网 IP 和端口。在家庭宽带 NAT 后面，或者几十个传感器同时上报数据时，直接维护点对点 TCP 连接成本极高。

这两个瓶颈，恰好引出了接下来的 JSON 封装与 MQTT 消息代理。

## 二、用 `QJsonObject` 与 `QJsonDocument` 封装结构化数据

要解决“字节流没有结构”的问题，最通用的方案是 JSON。Qt 6 的 JSON 支持直接内置在 `Qt::Core` 中，**不需要在 `CMakeLists.txt` 中额外引入其他模块**。

Qt 把 JSON 的构造拆成了三个层级清晰的轻量类：

- **`QJsonArray`**：有序数组，用 `append()` 依次追加元素（字符串、数值、布尔或子对象）。
- **`QJsonObject`**：键值对对象，用 `insert(key, value)` 写入字段，内部按 key 字典序存放。
- **`QJsonDocument`**：序列化与反序列化入口，接收一个根 `QJsonObject` 或根 `QJsonArray`，通过 `toJson()` 转成可供网络发送的 `QByteArray`。

下面演示如何自底向上拼装一个包含数组和嵌套子对象的完整 JSON 报文：

```cpp
// 1. 构造数组字段
QJsonArray flavorArray;
flavorArray.append("菠萝味");
flavorArray.append("苹果味");
flavorArray.append("草莓味");

// 2. 构造嵌套子对象
QJsonObject factoryObj;
factoryObj.insert("四川分公司", "成都市锦江区");
factoryObj.insert("云南分公司", "曲靖市");

// 3. 装配根对象
QJsonObject rootObj;
rootObj.insert("商品名称", "王老吉");
rootObj.insert("价格", 3.5);
rootObj.insert("口味", flavorArray);
rootObj.insert("生产厂家", factoryObj);

// 4. 打包并序列化为 UTF-8 字节流
QJsonDocument doc(rootObj);
QByteArray jsonData = doc.toJson(QJsonDocument::Indented);
```

序列化和调试输出时，有两个高频细节值得掌握：

```data title="QJsonDocument::toJson() 两种输出格式对比" note="toJson() 默认参数为 QJsonDocument::Indented；通过 TCP 或 MQTT 实际发包时建议切换为 Compact 以节省带宽。"
格式枚举 | 排版特点 | 适用场景
QJsonDocument::Indented | 带 4 空格缩进与换行 | 界面展示、日志排查、本地配置文件保存
QJsonDocument::Compact | 去除多余空白的紧凑单行 | TCP/MQTT 网络载荷传输、嵌入式低带宽链路
```

另外，在 Qt Creator 控制台打印 `QByteArray` 形式的 JSON 时，不要直接写 `qDebug() << jsonData`。默认的 `qDebug()` 会给字符串加引号并把换行符和 UTF-8 中文转义成 `\n` 和 `\x...`。改用 `qDebug().noquote() << jsonData;`（或先转为 `QString::fromUtf8(jsonData)`），才能看到整洁可读的原始排版。

## 三、从点对点升级到发布/订阅：`QMqttClient` 接入物联网云平台

解决了报文结构，再看第二个瓶颈：如何让分布在不同局域网里的上位机、手机和单片机无需知道彼此的 IP 地址就能稳定通信？

答案是引入基于 TCP 之上的 **MQTT 协议**。设备不再彼此直连，而是统一连接到公网上的 **Broker（消息代理服务器）**，所有消息按 **Topic（主题）** 路由：

- 设备 A 向主题 `temp004` **发布（Publish）** 一条消息；
- 凡是向 Broker **订阅（Subscribe）** 了 `temp004` 的客户端，都会立刻异步收到这条消息；
- 发布者与订阅者彼此不知道对方的 IP，随时可以独立上线或离线。

```sketch title="TCP 点对点直连与 MQTT 发布/订阅解耦架构对比" note="MQTT 底层仍运行在 TCP 之上，但引入 Broker 代理后，设备只需知道云端地址即可跨 NAT 互通。"
<svg viewBox="0 0 704 206">
  <rect class="panel" x="0" y="0" width="256" height="206" rx="12"/>
  <text class="caps" x="20" y="26">点对点 TCP 架构</text>
  <g class="node plain"><rect x="20" y="54" width="84" height="36" rx="4"/><text class="mid" x="62" y="72">客户端 A</text></g>
  <g class="node plain"><rect x="20" y="122" width="84" height="36" rx="4"/><text class="mid" x="62" y="140">客户端 B</text></g>
  <path class="edge hot" d="M104 72 H148" marker-end="url(#arrow)"/>
  <path class="edge hot" d="M104 140 H148" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="152" y="88" width="84" height="36" rx="4"/><text class="mid" x="194" y="106">固定 IP 服务</text></g>
  <text class="small mute mid" x="128" y="186">强依赖对端固定 IP 与端口</text>

  <rect class="panel" x="276" y="0" width="428" height="206" rx="12"/>
  <text class="caps" x="296" y="26">MQTT 发布/订阅架构 (基于 TCP)</text>
  <g class="node orange"><rect x="296" y="88" width="98" height="38" rx="4"/><text class="mid" x="345" y="102">发布端</text><text class="small mid" x="345" y="118">publish(topic)</text></g>
  <path class="edge" d="M394 107 H434" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="438" y="78" width="114" height="58" rx="4"/><text class="b mid" x="495" y="100">MQTT Broker</text><text class="small mid" x="495" y="120">bemfa.com:9501</text></g>

  <path class="edge" d="M552 96 H574 V64 H592" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="596" y="46" width="92" height="36" rx="4"/><text class="mid" x="642" y="64">Qt 上位机</text></g>
  <path class="edge" d="M552 118 H574 V150 H592" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="596" y="132" width="92" height="36" rx="4"/><text class="mid" x="642" y="150">嵌入式节点</text></g>
  <text class="small mute mid" x="490" y="186">按 Topic 路由转发，跨公网 NAT 零直连依赖</text>
</svg>
<svg viewBox="0 0 340 264">
  <rect class="panel" x="0" y="0" width="340" height="264" rx="12"/>
  <text class="caps" x="16" y="22">MQTT 发布/订阅路由流程</text>

  <g class="node orange"><rect x="60" y="36" width="220" height="34" rx="4"/><text class="mid" x="170" y="53">发布端：publish(Topic, Payload)</text></g>
  <path class="edge" d="M170 70 V94" marker-end="url(#arrow)"/>

  <g class="node blue"><rect x="40" y="98" width="260" height="44" rx="4"/><text class="b mid" x="170" y="114">云端 MQTT Broker</text><text class="small mid" x="170" y="132">如 bemfa.com:9501，按主题转发</text></g>

  <path class="edge" d="M110 142 V168 H86 V180" marker-end="url(#arrow)"/>
  <path class="edge" d="M230 142 V168 H254 V180" marker-end="url(#arrow)"/>

  <g class="node teal"><rect x="16" y="184" width="144" height="42" rx="4"/><text class="mid" x="88" y="200">Qt 客户端</text><text class="small mid" x="88" y="217">messageReceived</text></g>
  <g class="node teal"><rect x="180" y="184" width="144" height="42" rx="4"/><text class="mid" x="252" y="200">硬件终端</text><text class="small mid" x="252" y="217">subscribe(Topic)</text></g>
  <text class="small mute mid" x="170" y="248">两端只需连接 Broker，彼此解耦</text>
</svg>
```

### 1. CMake 接入与客户端初始化

Qt 6 官方提供了 `Qt6::Mqtt` 模块（需从源码或维护工具安装至当前 Qt 套件），在 `CMakeLists.txt` 中同时引入 `Network` 与 `Mqtt`：

```cmake
find_package(Qt6 6.5 REQUIRED COMPONENTS Core Widgets Mqtt Network)

target_link_libraries(MQTT-Server
    PRIVATE
        Qt::Core
        Qt::Widgets
        Qt6::Network
        Qt6::Mqtt
)
```

构造 `QMqttClient` 时，建议显式指定协议版本和心跳保活周期。像巴法云（`bemfa.com`，端口 `9501`）这类物联网平台普遍使用 **MQTT 3.1.1**，客户端 ID 直接填平台分配的私钥：

```cpp
client = new QMqttClient(this);
client->setProtocolVersion(QMqttClient::MQTT_3_1_1);
client->setKeepAlive(60); // 每 60 秒发送一次心跳包维持长连接
```

### 2. 三大核心信号与界面反馈联动

与 TCP 一样，MQTT 的连接、断线和收消息全部是异步事件。提前连接好三个信号，就能让状态灯、提示文字和日志框自动跟随真实网络状态切换：

```cpp
// 连接成功：状态灯变绿
connect(client, &QMqttClient::connected, this, [this]() {
    ui->label_connect_illustrate->setText("Success Connect");
    ui->label_connect->setStyleSheet("background-color: #2ecc71; border-radius: 10px;");
    ui->textBrowser->append("【系统】MQTT 服务器连接成功");
});

// 连接断开：状态灯恢复红色
connect(client, &QMqttClient::disconnected, this, [this]() {
    ui->label_connect_illustrate->setText("DisConnect");
    ui->label_connect->setStyleSheet("background-color: #e74c3c; border-radius: 10px;");
    ui->textBrowser->append("【系统】已断开连接");
});

// 收到订阅主题的消息：附带时间戳打印
connect(client, &QMqttClient::messageReceived, this,
        [this](const QByteArray &message, const QMqttTopicName &topic) {
            QString timeStr = QDateTime::currentDateTime().toString("yyyy-MM-dd HH:mm:ss");
            ui->textBrowser->append(
                QString("收到主题: %1 | 内容: %2 | 时间: %3")
                    .arg(topic.name(), QString::fromUtf8(message), timeStr));
        });
```

### 3. 连接、订阅与发布的参数校验

连接 Broker 前，应对服务器地址、端口和 Client-ID 做完整合法性检查，特别要验证 `toUShort(&ok)` 的转换结果，防止非数字端口或 `0` 端口被直接传进底层套接字：

```cpp
QString host = ui->lineEdit_mqtt_server_web->text().trimmed();
bool ok = false;
quint16 port = ui->lineEdit_mqtt_server->text().trimmed().toUShort(&ok);
QString clientId = ui->lineEdit_client_id->text().trimmed();

if (host.isEmpty() || !ok || port == 0 || clientId.isEmpty()) {
    ui->textBrowser->append("【错误】请正确填写服务器地址、端口号和 Client-ID");
    return;
}

client->setHostname(host);
client->setPort(port);
client->setClientId(clientId);
client->connectToHost();
```

执行订阅（`subscribe`）、取消订阅（`unsubscribe`）和发布（`publish`）时，同样要先判断 `client->state() == QMqttClient::Connected`，同时注意 Qt 6 区分了两个强类型包装类：

- 订阅与取消订阅接收 **`QMqttTopicFilter`**（支持 `+` 和 `#` 通配符）；
- 发布消息接收 **`QMqttTopicName`**（必须是具体主题名，不能含通配符）。

```cpp
// 订阅主题（QoS 0）
connect(ui->btn_topic, &QPushButton::clicked, this, [this]() {
    if (client->state() != QMqttClient::Connected) {
        ui->textBrowser->append("【提示】请先连接服务器再订阅");
        return;
    }
    QString topic = ui->lineEdit_topic->text().trimmed();
    if (topic.isEmpty()) return;
    client->subscribe(QMqttTopicFilter(topic), 0);
    ui->textBrowser->append("【订阅】" + topic);
});

// 按下回车直接发布消息
connect(ui->lineEdit_post_data, &QLineEdit::returnPressed, this, [this]() {
    if (client->state() != QMqttClient::Connected) {
        ui->textBrowser->append("【提示】请先连接服务器再发布");
        return;
    }
    QString topic = ui->lineEdit_post_topic->text().trimmed();
    QByteArray data = ui->lineEdit_post_data->text().toUtf8();
    if (topic.isEmpty()) return;

    client->publish(QMqttTopicName(topic), data, 0);
    ui->textBrowser->append(QString("【发布】主题: %1 | 内容: %2").arg(topic, QString::fromUtf8(data)));
});
```

## 四、三层技术选型与常见排错速查

在实际项目里，TCP、JSON 和 MQTT 并不是互斥替代关系，而是经常组合使用：例如用 JSON 组织传感器上报载荷（`QJsonDocument::Compact`），再放进 `client->publish()` 的 `QByteArray` 里通过 MQTT 发往云端。

下面整理了这三个环节在调试中最常见的排错点：

```data title="Qt 6 TCP / JSON / MQTT 常见排错对照表" note="网络通信程序排查时，优先区分“本地参数与连接状态错误”和“协议/编码格式错误”。"
现象 | 常见根因 | 修正方式
TCP 服务端无法被局域网访问 | listen 绑定了错误网卡 IP 或防火墙拦截端口 | 改用 QHostAddress::Any 并核对端口放行
TCP 未连接点击发送崩溃 | 服务端 tcp_socket 尚未赋值，客户端未判连接态 | 判空 tcp_socket，校验 ConnectedState
JSON 控制台打印乱码或带转义 | qDebug() 默认转义 QByteArray 的换行与中文 | 改用 qDebug().noquote() << jsonData
MQTT 一直连不上云端 Broker | 协议版本不匹配、端口错误或 Client-ID 含空格 | 设 MQTT_3_1_1，所有输入先调用 trimmed()
MQTT 发布后收不到回调 | 未先订阅同一主题，或订阅时客户端尚未 Connected | 连接成功后再 subscribe，核对 Topic 拼写
```

## 小结

从裸 TCP 到 JSON 再到 MQTT，表面上是三套不同的 Qt 类库，实际上正好拼出了一套完整的网络通信技术栈：

1. **传输层基础（`QTcpServer` / `QTcpSocket`）**：建立异步事件驱动意识，分清监听套接字与数据套接字，所有读写都在连接状态校验之后完成。
2. **载荷层表达（`QJsonObject` / `QJsonArray` / `QJsonDocument`）**：无需额外依赖即可把复杂业务对象序列化为跨平台字节流，按场景选择 `Indented` 或 `Compact`。
3. **物联网总线（`QMqttClient`）**：用 Broker 和 Topic 摆脱固定 IP 束缚，把连接、订阅、发布与 UI 状态指示灯收拢成一套防呆闭环。

如果后续还要在此基础上扩展多客户端并发聊天室或远程硬件仪表盘，只需把单指针 `tcp_socket` 升级为 `QList<QTcpSocket*>`，并把 `QMqttClient` 的消息载荷统一换成 `QJsonDocument::fromJson()` 解析，就能顺畅演进为完整的工业级上位机架构。
