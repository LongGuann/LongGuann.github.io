---
title: "纯虚函数、虚析构与多态连接管理：从 poll 服务器到内存安全"
description: "基于定长槽位 poll 服务器与 AddressSanitizer 实测，按因果链拆解纯虚函数接口契约、虚析构防泄漏、纯虚析构链接机制、构造与析构期的虚表切换，以及对应的测试辨析与面试考点。"
date: 2026-12-10
tag: "C++"
tags:
  - "C++"
  - "多态"
  - "虚析构"
  - "网络编程"
---

写网络服务时，我们常常需要用一套主循环同时维护多种协议连接。比如在一个 `poll` 服务器里，定长数组 `Session* clients[4]` 里同时挂着回显连接 `EchoSession` 和转大写连接 `UpperSession`，主循环只管调用 `onReadable()` 和 `onWritable()`，新增协议时循环代码一行也不用改。

这套设计跑起来很顺滑，但只要把基类 `Session` 的析构函数漏写一个 `virtual`，在断开连接执行 `delete clients[i]` 时，AddressSanitizer 就会立刻报出 `new-delete-type-mismatch`，派生类成员 `std::string` 持有的堆内存也会整块泄漏。

更让人容易困惑的是，如果为了把基类变成抽象类，把析构函数写成纯虚函数 `virtual ~Session() = 0;`，却忘记给它补上函数体，代码编译阶段能正常通过，链接阶段却会在派生类析构函数里直接报错。

这些看似分散的规则，其实都来自同一套对象生命周期机制：**纯虚函数在编译期锁死接口契约，运行期通过 `vptr` 完成业务方法与析构入口的动态分派，而销毁对象时编译器一定会沿继承链静态向上调用基类析构函数。**

本文以 `IHandler`、`poll` 多态服务器和 `AddressSanitizer` 实测为主线，按以下五步依次拆解：

1. **纯虚函数与抽象类契约**：理清抽象类的使用边界、`override` 防止漏写 `const` 的作用，以及空类与接口类的内存大小差异。
2. **多态 `poll` 槽位服务器实战**：展示 `Session*` 槽位表如何屏蔽协议差异，复盘 5 并发联调结果与编码中遇到的三处典型工程故障。
3. **虚析构与内存泄漏实测**：用 `Server` 资源闭环和 `Base`/`Derived` 实测对比非虚析构与虚析构的行为，说明为什么非多态类不该默认加 `virtual`。
4. **纯虚析构与构造/析构期的虚表切换**：解释纯虚析构必须有函数体的链接根因，并通过实例看清构造和析构期间 `vptr` 如何切换回基类。
5. **常见易错辨析与面试核心考点**：用四道典型测试题检验机制细节，并梳理虚表与析构相关的高频追问，文末附交互复习卡片。

## 一、纯虚函数与抽象类：编译期锁死接口契约

在普通虚函数声明末尾加上 `= 0`，就得到一个纯虚函数。只要类里包含至少一个纯虚函数，它就是抽象类。

抽象类用来表达“协议”或“能力接口”，工程中常以 `I` 作为前缀命名。比如给网络消息分发器定义一个抽象基类 `IHandler`：

```cpp
class IHandler {
public:
    virtual ~IHandler() = default;
    virtual void handle(int fd, const std::string& msg) = 0;
    virtual std::string name() const = 0;
};
```

围绕抽象类，有三条编译期铁律需要记牢：

- **不能直接实例化，也不能按值传递**：`IHandler h;` 或 `void f(IHandler h)` 都会直接编译失败，只能通过指针 `IHandler*` 或引用 `IHandler&` 指向具体的派生类对象。
- **派生类必须实现全部纯虚函数**：哪怕漏实现了一个，这个派生类本身依然是抽象类，同样无法创建对象。
- **重写时必须保证签名完全一致**：如果基类声明的是 `virtual std::string name() const = 0;`，而 `EchoHandler` 写成了 `std::string name()`（漏了 `const`），两者在 C++ 中属于不同的函数签名。派生类版本不会重写基类，而是把基类版本隐藏起来，导致 `EchoHandler` 依然带着未实现的纯虚函数，无法实例化。

在派生类方法后加上 `override`，编译器会在函数声明处直接校验签名是否与基类匹配，把这类漏写 `const` 的错误提前暴露出来。

从对象内存开销来看，有没有虚函数也会立刻反映在 `sizeof` 上。在 64 位 Linux GCC 环境下，对比一个空类和一个只含纯虚析构的接口类，结果很明确。

```data title="空类与接口类的大小对比（64 位 Linux GCC）" note="纯虚函数本身只占静态虚表里的槽位，对象内新增的 8 字节是虚函数表指针 vptr。"
类型 | 定义 | sizeof（字节） | 原因
Empty | struct Empty {}; | 1 | 保证数组或独立对象拥有互异地址的占位字节
Interface | struct Interface { virtual ~Interface() = 0; }; | 8 | 含 1 个 64 位 vptr，不再需要 1 字节占位
```

## 二、多态 `poll` 服务器：主循环如何做到一行不改

明确了抽象类的契约作用后，把它放进真实的 Linux `poll` 服务器里，就能直观看到多态带来的解耦效果。

我们定义抽象基类 `Session`，要求所有具体连接实现四个纯虚接口：`onReadable()` 负责读数据、`onWritable()` 返回待发回的数据、`closed()` 汇报连接状态、`typeName()` 返回协议名称。

```cpp
class Session {
public:
    virtual ~Session();
    virtual void onReadable() = 0;
    virtual std::string onWritable() = 0;
    virtual bool closed() const = 0;
    virtual const char* typeName() const = 0;

    int fd() const { return fd_; }
    const std::string& peer() const { return peer_; }

protected:
    Session(int fd, std::string peer) : fd_(fd), peer_(std::move(peer)) {}
    int fd_ = -1;
    std::string peer_;
};
```

基于 `Session`，分别派生出原样回显的 `EchoSession` 和把字母转为大写的 `UpperSession`。两者各自维护输入缓冲 `std::string in_` 和关闭标记 `bool closed_`。

服务端用定长指针数组 `Session* clients[4]` 管理最多 4 个并发连接。新连接到来时，只有在 `accept` 创建对象这一处决定 `new EchoSession` 还是 `new UpperSession`；一旦放进槽位数组，后面的 `poll` 读写与清理循环只通过 `Session*` 调虚函数，完全不知道底层是什么协议。

```sketch title="poll 主循环只依赖 Session* 接口，满槽时直接拒绝新连接" note="桌面端按请求流向从左到右排列，移动端改为上下排列；读写循环不包含任何协议类型判断。"
<svg viewBox="0 0 704 236">
  <rect class="panel" x="0" y="0" width="704" height="236" rx="12"/>
  <text class="caps" x="20" y="26">POLL EVENT LOOP</text>

  <g class="node blue"><rect x="20" y="64" width="112" height="40" rx="6"/><text class="mid" x="76" y="84">listen_fd</text></g>
  <path class="edge" d="M132 84 H174" marker-end="url(#arrow)"/>
  <text class="small" x="136" y="76">accept</text>

  <g class="node orange"><rect x="180" y="64" width="116" height="40" rx="6"/><text class="mid" x="238" y="84">查找空槽位</text></g>

  <path class="edge hot" d="M238 104 V162 H166" marker-end="url(#arrow)"/>
  <text class="small accent" x="246" y="138">4 槽全满</text>
  <g class="node clay"><rect x="20" y="144" width="140" height="36" rx="18"/><text class="small mid" x="90" y="162">打日志并 close(fd)</text></g>

  <path class="edge" d="M296 84 H348" marker-end="url(#arrow)"/>
  <text class="small" x="304" y="76">有空槽</text>

  <rect class="window" x="354" y="38" width="154" height="174" rx="8"/>
  <text class="small b" x="366" y="56">Session* clients[4]</text>
  <g class="node teal"><rect x="366" y="68" width="130" height="28" rx="4"/><text class="small mid" x="431" y="82">[0] EchoSession</text></g>
  <g class="node violet"><rect x="366" y="102" width="130" height="28" rx="4"/><text class="small mid" x="431" y="116">[1] UpperSession</text></g>
  <g class="node teal"><rect x="366" y="136" width="130" height="28" rx="4"/><text class="small mid" x="431" y="150">[2] EchoSession</text></g>
  <g class="node plain"><rect x="366" y="170" width="130" height="28" rx="4"/><text class="small mid" x="431" y="184">[3] nullptr</text></g>

  <path class="edge" d="M508 124 H548" marker-end="url(#arrow)"/>
  <rect class="window" x="554" y="56" width="130" height="136" rx="8"/>
  <text class="small b" x="566" y="74">多态统一调度</text>
  <g class="node plain"><rect x="566" y="84" width="106" height="28" rx="4"/><text class="small mid" x="619" y="98">onReadable()</text></g>
  <g class="node plain"><rect x="566" y="118" width="106" height="28" rx="4"/><text class="small mid" x="619" y="132">onWritable()</text></g>
  <g class="node blue"><rect x="566" y="152" width="106" height="28" rx="4"/><text class="small mid" x="619" y="166">delete clients[i]</text></g>
</svg>
<svg viewBox="0 0 340 430">
  <rect class="panel" x="0" y="0" width="340" height="430" rx="12"/>
  <text class="caps" x="16" y="24">POLL EVENT LOOP</text>

  <g class="node blue"><rect x="16" y="40" width="128" height="34" rx="6"/><text class="small mid" x="80" y="57">listen_fd accept</text></g>
  <path class="edge" d="M144 57 H182" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="188" y="40" width="136" height="34" rx="6"/><text class="small mid" x="256" y="57">查找 clients 空槽</text></g>

  <path class="edge hot" d="M256 74 V108 H172" marker-end="url(#arrow)"/>
  <text class="small accent" x="262" y="98">4 槽全满</text>
  <g class="node clay"><rect x="16" y="92" width="150" height="32" rx="16"/><text class="small mid" x="91" y="108">打日志并 close(fd)</text></g>

  <path class="edge" d="M256 74 V142" marker-end="url(#arrow)"/>
  <rect class="window" x="16" y="148" width="308" height="122" rx="8"/>
  <text class="small b" x="28" y="166">Session* clients[4]（有空槽放入）</text>
  <g class="node teal"><rect x="28" y="178" width="136" height="32" rx="4"/><text class="small mid" x="96" y="194">[0] EchoSession</text></g>
  <g class="node violet"><rect x="176" y="178" width="136" height="32" rx="4"/><text class="small mid" x="244" y="194">[1] UpperSession</text></g>
  <g class="node teal"><rect x="28" y="220" width="136" height="32" rx="4"/><text class="small mid" x="96" y="236">[2] EchoSession</text></g>
  <g class="node plain"><rect x="176" y="220" width="136" height="32" rx="4"/><text class="small mid" x="244" y="236">[3] nullptr</text></g>

  <path class="edge" d="M170 270 V302" marker-end="url(#arrow)"/>
  <rect class="window" x="16" y="308" width="308" height="106" rx="8"/>
  <text class="small b" x="28" y="326">主循环只通过 Session* 调虚函数</text>
  <g class="node plain"><rect x="28" y="338" width="136" height="28" rx="4"/><text class="small mid" x="96" y="352">onReadable()</text></g>
  <g class="node plain"><rect x="176" y="338" width="136" height="28" rx="4"/><text class="small mid" x="244" y="352">onWritable()</text></g>
  <g class="node blue"><rect x="28" y="374" width="284" height="28" rx="4"/><text class="small mid" x="170" y="388">closed() 为真时 close + delete clients[i]</text></g>
</svg>
```

实测启动服务端并同时连入 5 个客户端时，前 4 个连接依次进入槽位 0 到 3。其中 `EchoSession` 原样回显 `"hello"`，`UpperSession` 返回 `"HELLO"`，第 5 个连接被立即关闭，服务端打印满槽日志并保持稳定运行：

```text
Server listening on port 18889 (mode=mix)
[EchoSession 127.0.0.1:50798] connected (slot=0)
[UpperSession 127.0.0.1:50808] connected (slot=1)
[EchoSession 127.0.0.1:50818] connected (slot=2)
[UpperSession 127.0.0.1:50826] connected (slot=3)
[EchoSession 127.0.0.1:50798] read 5 bytes
[UpperSession 127.0.0.1:50808] read 5 bytes
[Server] slots full (4), reject 127.0.0.1:50828
[EchoSession 127.0.0.1:50798] destroyed
[UpperSession 127.0.0.1:50808] destroyed
```

在编写和联调这组练习的过程中，有四处非常典型的编码坑值得顺手记下：

- **POSIX 返回值判断写反**：`setsockopt`、`bind`、`listen` 成功返回 `0`，失败返回 `-1`。如果误写成 `if (!::bind(...))`，成功反而会被当成失败直接退出，一律应判断 `< 0`。
- **空槽查找的 `break` 位置与循环边界**：`break` 必须放在 `if (clients[i] == nullptr)` 分支内部，且循环上限应是 `i < kMaxClients`。把 `break` 写到 `if` 外面会导致第 2 个连接检查完槽位 0 就跳出循环，直接被误判为满槽。
- **`onWritable()` 取出数据后必须清空 `in_`**：使用 `std::string tmp = std::move(in_); in_.clear();` 移出数据后立刻清空，避免下次触发事件时重复发送旧内容；转大写时对每个字符先转为 `unsigned char` 再传入 `std::toupper`，防止负值 `char` 触发未定义行为。
- **成员函数内误调自身**：在 `name()` 里打印 `name()` 会触发无限递归直到栈溢出，同时非 `void` 函数缺少 `return` 语句属于未定义行为。

## 三、虚析构与内存泄漏实测：为什么 `delete clients[i]` 离不开 `virtual`

回到主循环最后一段清理代码：当连接关闭时，程序执行 `delete clients[i];`。这里的 `clients[i]` 静态类型是 `Session*`，运行期实际指向的却是 `EchoSession` 或 `UpperSession`。

为了把“基类析构不加 `virtual`”的后果看清楚，我们先用最简模型做一个实测：

```cpp
struct Base {
    ~Base() { std::cout << "~Base\n"; }        // 非虚析构
};

struct Derived : Base {
    std::string buf;
    Derived() : buf(1024, 'x') {}
    ~Derived() { std::cout << "~Derived\n"; }
};

int main() {
    Base* p = new Derived;
    delete p;
}
```

使用 `-fsanitize=address` 编译运行后，输出只有一行 `~Base`，并且 AddressSanitizer 立刻中止进程，报出类型不匹配：

```text
ERROR: AddressSanitizer: new-delete-type-mismatch
  size of the allocated type:   32 bytes;
  size of the deallocated type: 1 bytes.
```

按提示临时关闭尺寸不匹配拦截（`ASAN_OPTIONS=new_delete_type_mismatch=0`）继续运行，LeakSanitizer 又立刻抓出了 `buf` 的堆内存泄漏：

```text
Direct leak of 1025 byte(s) in 1 object(s) allocated from:
    ... std::basic_string ... Derived::Derived()
```

原因很直接。因为 `~Base()` 不是虚函数，`delete p` 按 `p` 的静态类型 `Base*` 做了静态绑定，只调用了 `~Base()`，并按空类 `Base` 的大小（1 字节）归还内存。`~Derived()` 完全没有执行，成员 `buf` 的析构函数也跟着被跳过，1024 个 `'x'` 加 1 个结尾 `'\0'` 共 1025 字节的堆空间永久泄漏。

同样地，在我们的 `poll` 服务器里，如果把 `Session::~Session()` 改成非虚，除了 `-Wall` 编译期会弹出 `-Wdelete-non-virtual-dtor` 警告，运行期也会看到 `[EchoSession ...] destroyed` 日志彻底消失，超过短字符串优化（SSO）长度的 `in_` 缓冲全部泄漏。

```sketch title="非虚析构按静态类型跳过子类，虚析构通过 vptr 走完完整析构链" note="非虚析构场景下 Derived 成员 buf 未释放且归还大小不匹配；虚析构场景下先析构子类再析构基类。"
<svg viewBox="0 0 704 236">
  <rect class="panel" x="0" y="0" width="344" height="236" rx="12"/>
  <text class="caps" x="16" y="26">NON-VIRTUAL DESTRUCTOR</text>
  <g class="node blue"><rect x="16" y="48" width="94" height="32" rx="4"/><text class="small mid" x="63" y="64">Base* p</text></g>
  <path class="edge hot" d="M110 64 H150" marker-end="url(#arrow)"/>
  <text class="small accent" x="112" y="56">静态绑定</text>
  <g class="node clay"><rect x="156" y="48" width="170" height="32" rx="4"/><text class="small mid" x="241" y="64">只执行 ~Base() (1B)</text></g>

  <rect class="window" x="156" y="102" width="170" height="82" rx="8"/>
  <text class="small accent" x="168" y="120">~Derived() 被跳过</text>
  <g class="node clay"><rect x="168" y="132" width="146" height="38" rx="4"/><text class="small mid" x="241" y="151">buf 1025B 堆内存泄漏</text></g>
  <text class="small accent" x="16" y="216">ASan: new-delete-type-mismatch + leak</text>

  <rect class="panel" x="360" y="0" width="344" height="236" rx="12"/>
  <text class="caps" x="376" y="26">VIRTUAL DESTRUCTOR</text>
  <g class="node blue"><rect x="376" y="48" width="94" height="32" rx="4"/><text class="small mid" x="423" y="64">Base* p</text></g>
  <path class="edge" d="M470 64 H510" marker-end="url(#arrow)"/>
  <text class="small" x="476" y="56">查 vptr</text>
  <g class="node teal"><rect x="516" y="48" width="170" height="32" rx="4"/><text class="small mid" x="601" y="64">1. ~Derived() + 释放 buf</text></g>
  <path class="edge" d="M601 80 V116" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="516" y="122" width="170" height="32" rx="4"/><text class="small mid" x="601" y="138">2. 静态调用 ~Base()</text></g>
  <path class="edge" d="M601 154 V178" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="516" y="182" width="170" height="28" rx="4"/><text class="small mid" x="601" y="196">3. 按真实大小释放内存</text></g>
</svg>
<svg viewBox="0 0 340 460">
  <rect class="panel" x="0" y="0" width="340" height="218" rx="12"/>
  <text class="caps" x="16" y="24">NON-VIRTUAL DESTRUCTOR</text>
  <g class="node blue"><rect x="16" y="40" width="90" height="32" rx="4"/><text class="small mid" x="61" y="56">Base* p</text></g>
  <path class="edge hot" d="M106 56 H148" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="154" y="40" width="170" height="32" rx="4"/><text class="small mid" x="239" y="56">静态绑定只调 ~Base()</text></g>
  <rect class="window" x="16" y="92" width="308" height="82" rx="8"/>
  <text class="small accent" x="28" y="110">~Derived() 完全未执行</text>
  <g class="node clay"><rect x="28" y="122" width="284" height="38" rx="4"/><text class="small mid" x="170" y="141">buf 1025B 堆内存泄漏 + 尺寸不匹配 UB</text></g>
  <text class="small accent" x="16" y="198">结果：只打印 ~Base，ASan 报错</text>

  <rect class="panel" x="0" y="232" width="340" height="228" rx="12"/>
  <text class="caps" x="16" y="256">VIRTUAL DESTRUCTOR</text>
  <g class="node blue"><rect x="16" y="274" width="90" height="32" rx="4"/><text class="small mid" x="61" y="290">Base* p</text></g>
  <path class="edge" d="M106 290 H148" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="154" y="274" width="170" height="32" rx="4"/><text class="small mid" x="239" y="290">1. 查 vptr 调 ~Derived()</text></g>
  <path class="edge" d="M239 306 V338" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="16" y="344" width="308" height="32" rx="4"/><text class="small mid" x="170" y="360">2. 释放成员 buf 并静态调用 ~Base()</text></g>
  <path class="edge" d="M170 376 V402" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="16" y="408" width="308" height="32" rx="4"/><text class="small mid" x="170" y="424">3. 按 Derived 真实大小归还内存</text></g>
</svg>
```

既然虚析构能避免内存泄漏，是不是应该给每个类都默认加上 `virtual`？答案是否定的。

对于服务器里的 `Buffer`、`SocketAddr`、`PollPoller` 这类不打算被继承、也不会通过基类指针删除的工具类或值类型，加上 `virtual` 会带来明确代价：

- **每个对象平白增加 8 字节 `vptr`**：小对象放进连续数组时会显著膨胀，并降低 CPU 缓存命中率。
- **破坏平凡类型性质并误导设计意图**：`std::string`、`std::vector` 的析构都不是虚函数，正因如此工程中绝不应当公有继承 STL 容器；对不希望被继承的类，现代 C++ 可以直接标记 `final`。

## 四、纯虚析构链接机制与构造、析构期的虚表切换

看清了虚析构的运行机制，再来拆解两个更容易踩坑的进阶问题：纯虚析构为什么必须写函数体，以及构造函数和析构函数里调用虚函数会发生什么。

### 1. 纯虚析构为什么必须提供定义

把上文 `session.h` 里的 `virtual ~Session();` 改成 `virtual ~Session() = 0;`，同时把 `session.cpp` 里的 `Session::~Session() = default;` 删掉，重新编译链接时会出现如下报错：

```text
in function `EchoSession::~EchoSession()':
undefined reference to `Session::~Session()'
collect2: error: ld returned 1 exit status
```

报错发生的位置非常说明问题：它不在 `main` 里，而在 `EchoSession::~EchoSession()` 里。普通纯虚函数被派生类重写后不会被隐式调用，所以不需要函数体；但析构函数不同，**派生类析构函数体执行完后，编译器一定会静态插入一条对基类析构函数的调用**。

只要缺少基类析构函数的定义，链接器就会找不到 `Session::~Session()` 的符号。当你想把一个类声明为抽象类、但又没有其他合适的纯虚函数时，可以把析构写成纯虚函数，同时在类外补上 `= default;` 或 `{}`。

### 2. 构造和析构期间，虚函数不会派发到派生类

看下面这段测试代码：

```cpp
struct Base {
    Base() { log(); }
    virtual ~Base() { log(); }
    virtual void log() const { std::cout << "Base "; }
};

struct Derived : Base {
    void log() const override { std::cout << "Derived "; }
};

int main() {
    Base* p = new Derived();
    delete p;
}
```

这段代码的实际输出不是 `Base Derived`，而是 `Base Base`。背后的原因是对象在生命周期不同阶段，`vptr` 指向的虚函数表在动态变化。

```sketch title="构造与析构阶段 vptr 逐层切换，基类阶段永远只指向 Base 虚表" note="阶段 1 与阶段 4 中 Derived 尚未初始化或已经销毁，因此 vptr 均指向 Base vtable。"
<svg viewBox="0 0 704 176">
  <rect class="panel" x="0" y="0" width="704" height="176" rx="12"/>
  <text class="caps" x="20" y="26">VPTR LIFECYCLE OF DERIVED</text>

  <g class="node orange"><rect x="20" y="52" width="146" height="54" rx="6"/>
    <text class="small b mid" x="93" y="70">1. Base() 构造</text>
    <text class="small mid" x="93" y="90">vptr -&gt; Base</text>
  </g>
  <path class="edge" d="M166 79 H192" marker-end="url(#arrow)"/>

  <g class="node teal"><rect x="198" y="52" width="146" height="54" rx="6"/>
    <text class="small b mid" x="271" y="70">2. Derived() 运行</text>
    <text class="small mid" x="271" y="90">vptr -&gt; Derived</text>
  </g>
  <path class="edge" d="M344 79 H370" marker-end="url(#arrow)"/>

  <g class="node blue"><rect x="376" y="52" width="146" height="54" rx="6"/>
    <text class="small b mid" x="449" y="70">3. ~Derived() 析构</text>
    <text class="small mid" x="449" y="90">vptr -&gt; Derived</text>
  </g>
  <path class="edge" d="M522 79 H548" marker-end="url(#arrow)"/>

  <g class="node orange"><rect x="554" y="52" width="130" height="54" rx="6"/>
    <text class="small b mid" x="619" y="70">4. ~Base() 析构</text>
    <text class="small mid" x="619" y="90">vptr -&gt; Base</text>
  </g>

  <text class="small accent mid" x="93" y="136">log() -&gt; Base</text>
  <text class="small mid" x="271" y="136">正常多态阶段</text>
  <text class="small mid" x="449" y="136">销毁 Derived 成员</text>
  <text class="small accent mid" x="619" y="136">log() -&gt; Base</text>
</svg>
<svg viewBox="0 0 340 310">
  <rect class="panel" x="0" y="0" width="340" height="310" rx="12"/>
  <text class="caps" x="16" y="24">VPTR LIFECYCLE OF DERIVED</text>

  <g class="node orange"><rect x="16" y="40" width="308" height="44" rx="6"/>
    <text class="small b" x="28" y="58">1. Base() 构造</text>
    <text class="small end" x="312" y="58">vptr -&gt; Base</text>
    <text class="small accent" x="28" y="74">Derived 未初始化，log() 落到 Base</text>
  </g>
  <path class="edge" d="M170 84 V104" marker-end="url(#arrow)"/>

  <g class="node teal"><rect x="16" y="110" width="308" height="40" rx="6"/>
    <text class="small b" x="28" y="130">2. Derived() 与运行期</text>
    <text class="small end" x="312" y="130">vptr -&gt; Derived</text>
  </g>
  <path class="edge" d="M170 150 V170" marker-end="url(#arrow)"/>

  <g class="node blue"><rect x="16" y="176" width="308" height="40" rx="6"/>
    <text class="small b" x="28" y="196">3. ~Derived() 析构子类成员</text>
    <text class="small end" x="312" y="196">vptr -&gt; Derived</text>
  </g>
  <path class="edge" d="M170 216 V236" marker-end="url(#arrow)"/>

  <g class="node orange"><rect x="16" y="242" width="308" height="48" rx="6"/>
    <text class="small b" x="28" y="260">4. ~Base() 析构</text>
    <text class="small end" x="312" y="260">vptr -&gt; Base</text>
    <text class="small accent" x="28" y="278">Derived 已销毁，vptr 切回 Base，log() 落到 Base</text>
  </g>
</svg>
```

构造 `Base` 时，派生类成员还未初始化；析构 `Base` 时，派生类成员已经被销毁。为了避免访问无效内存，编译器在两个阶段都把 `vptr` 定向到 `Base` 的虚表。工程上应当遵守一条底线：不要在构造函数和析构函数里调用虚函数，如果误调到纯虚函数还会直接触发运行时崩溃。

## 五、常见易错辨析与面试核心考点

下面通过四道典型代码与概念测试题检验前面讲到的机制边界，再整理面试中最高频的连环追问。

### 1. 典型测试辨析

```cases title="多态与虚析构四道易错题辨析" note="覆盖签名隐藏、构造/析构期虚表切换、空类对象模型与虚函数边界。"
## Q1 抽象类签名匹配
tag: 签名隐藏
q: 基类声明 virtual std::string name() const = 0;，派生类写 std::string name()（无 const），实例化能否通过？
结论 | ok | 不能编译；无 const 属于不同签名，隐藏而非重写，派生类仍是抽象类
常见误判 | bad | 误以为是因为“内容可改造成安全问题”直接报错
建议 | note | 重写一律加 override，让编译器在函数声明行立刻报错

## Q2 构造与析构期调用虚函数
tag: vptr 切换
q: Base() 与 ~Base() 内均调用虚函数 log()，new Derived() 再 delete 后输出什么？
结论 | ok | 输出 Base Base
常见误判 | bad | 误选 Base Derived，忽略了进入 ~Base() 前 vptr 会切回 Base 虚表
建议 | note | 永远不要在构造函数或析构函数中调用虚函数

## Q3 空类与纯虚接口类的 sizeof
tag: 对象模型
q: 64 位 Linux GCC 下，sizeof(Empty) 与 sizeof(Interface) 分别是多少？
结论 | ok | 1 字节和 8 字节
常见误判 | bad | 误以为空类自带指针占 8 字节，接口类再加虚表占 16 字节
建议 | note | 空类无 vptr，仅靠 1 字节占位保证地址唯一；接口类含 1 个 8 字节 vptr

## Q4 虚函数遗传性与虚构造判断
tag: 概念边界
q: Derived 析构省略 virtual 后其子类还会多态析构吗？构造函数能声明为 virtual 吗？
结论 | ok | virtual 向下自动遗传，子类析构仍为虚；构造函数绝不能为 virtual
常见误判 | bad | 容易漏掉“构造函数不能为 virtual”这一错误选项
建议 | note | vptr 在构造函数内才初始化，多态创建对象应使用工厂模式或 clone()
```

### 2. 高频面试考点速查

面试考察 C++ 运行时多态时，通常会沿着“虚表分布 → 限制清单 → 析构安全”三条线连环追问：

- **`vtable` 与 `vptr` 的归属与分区**：`vtable` 在编译期生成，每个含虚函数的类一份，通常存于只读数据段 `.rodata`；`vptr` 每个对象一份，占 8 字节（64 位），在构造函数初始化阶段填入对应类的虚表地址。
- **为什么多态基类析构必须为 `virtual`（或 `protected` 非虚）**：防止通过基类指针 `delete` 派生类对象时跳过派生类析构函数，引发内存泄漏和尺寸不匹配未定义行为。如果确实禁止通过基类指针销毁，也可以将析构设为 `protected` 非虚，避免引入不必要的 `vptr`。
- **不能声明为 `virtual` 的函数清单**：如下表所示，核心限制都绕不开“需要 `this` 指针找到 `vptr`”以及“编译期必须能确定虚表槽位数量”。

```data title="C++ 中不能声明为 virtual 的函数及其底层原因" note="inline 与 virtual 语法上可并存，但通过基类指针动态派发时编译器会忽略 inline。"
函数类型 | 能否 virtual | 底层原因
构造函数 | 不能 | vptr 在构造函数内才初始化，构造前对象与 vptr 均不存在
静态成员函数 | 不能 | 无 this 指针，无法访问对象头部的 vptr
友元函数 | 不能 | 不属于类的成员函数，不存在继承与重写关系
成员函数模板 | 不能 | 编译期无法确定实例化数量，无法固定 vtable 槽位大小
```

回到开篇的 `poll` 服务器场景：用纯虚函数定好 `Session` 契约，用 `override` 守住签名边界，用 `virtual ~Session()` 兜住连接销毁时的资源闭环，整套多态连接管理才算在编译期、运行期和内存安全上全部闭合。

# Cards

type: basic
tags: Cpp/Polymorphism
uuid: 8d6a1f34-2e91-4b72-9c15-7e3a5b21c401

## 派生类漏写 const 导致无法实例化

Front
基类声明了 `virtual std::string name() const = 0;`，派生类实现为 `std::string name()`（漏写 `const` 且未写 `override`），为什么实例化派生类时会编译报错？

Back
带 `const` 与不带 `const` 的成员函数签名不同（`this` 指针类型不同）。派生类的 `name()` 只是隐藏而非重写基类接口，派生类仍然继承了未实现的纯虚函数 `name() const = 0`，因此自身仍是抽象类，无法实例化。

---

type: basic
tags: Cpp/Polymorphism
uuid: 4f2c9b81-6a13-4d58-8e42-1c9a3d74f502

## 构造与析构期间调用虚函数的行为

Front
在基类 `Base` 的构造函数和析构函数中都调用虚函数 `log()`，执行 `Base* p = new Derived(); delete p;` 会输出什么？为什么？

Back
输出 `Base Base`。构造 `Base` 时 `Derived` 尚未初始化，进入 `~Base()` 前 `Derived` 已销毁，编译器在这两个阶段都会把对象的 `vptr` 指向 `Base` 的虚函数表，因此不会发生向派生类的动态派发。

---

type: cloze
tags: Cpp/Polymorphism
uuid: 9b3e7c42-1d84-4a69-b527-6e8f2a90d603

## 纯虚析构函数必须提供函数体

将基类析构声明为纯虚函数 `virtual ~Session() = 0;` 后，仍必须在类外提供函数体定义。原因是派生类析构函数执行结束时，编译器一定会 {{c1::静态调用基类析构函数}}，若缺少定义会在 {{c2::链接阶段}} 报 `undefined reference`。

Extra
当希望一个类成为抽象类（禁止实例化）却没有其他合适的纯虚函数时，常采用纯虚析构加类外 `Foo::~Foo() = default` 定义的写法。

---

type: basic
tags: Cpp/Polymorphism
uuid: 3a7d5e19-8c46-4f21-a903-5b4c8e12f704

## 构造函数为什么不能声明为 virtual

Front
为什么 C++ 语法禁止将构造函数声明为 `virtual`？如果想实现多态创建对象，工程上通常怎么做？

Back
调用虚函数依赖对象内部的 `vptr` 查虚表，而 `vptr` 本身是在构造函数执行期间才被初始化的，对象尚未构造完成时不存在可用的 `vptr`。工程上实现多态创建通常采用工厂模式，或在已有对象上提供 `clone()` 虚函数。
