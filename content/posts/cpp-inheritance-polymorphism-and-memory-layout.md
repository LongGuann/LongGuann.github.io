---
title: "从服务器封装看 C++ 继承、多态与多继承内存布局"
description: "通过 HttpServer、EchoServer 与 FileServer 两组网络服务示例，按因果链拆解 C++ 继承权限、虚函数动态分派、对象切片、多继承构造次序与基类指针地址偏移。"
date: 2026-12-09
tag: "C++"
tags:
  - "C++"
  - "面向对象"
  - "多态"
  - "内存布局"
---

写网络服务框架时，常常需要用统一的入口管理不同类型的服务。比如一个进程里同时挂着 `HttpServer` 和 `EchoServer`，我们希望放进同一个 `Server*` 数组里循环调用 `start()` 和 `handle()`。

如果把写法稍微改一下，把 `Server* p = &http;` 换成按值拷贝的 `Server copy = http;`，同样的 `handle("/index.html")` 调用就会突然退回基类版本，不再执行 `HttpServer` 的逻辑。

再进一步，如果把日志能力 `ILogger` 和编解码能力 `ICodec` 通过多继承并入 `FileServer`，然后分别用 `Server*`、`ILogger*`、`ICodec*` 指向同一个 `FileServer` 对象，打印出来的三个指针地址竟然各不相同。

这些看似零散的现象，背后其实受同一套机制支配：**继承权限决定了编译期谁能看见成员，虚函数表指针（`vptr`）决定了运行期调用哪个实现，而多继承的对象布局本质上是按声明顺序把各个基类子对象依次拼接在一起。**

本文以今天的一组 C++ 服务器封装练习为主线，按以下五步依次拆解：

1. **继承权限边界**：先明确 `public`、`protected`、`private` 三种继承如何收缩基类成员的可见性。
2. **单继承与运行时多态**：用 `Server`、`HttpServer` 和 `EchoServer` 说明 `virtual`、`override` 与虚析构函数如何支撑统一调度。
3. **对象切片（Object Slicing）**：拆解为什么 `Server copy = http;` 会丢失派生类行为，对比指针调度与值拷贝的本质差异。
4. **多继承的构造次序与同名歧义**：通过 `FileServer` 验证构造、析构的严格对称顺序，以及同名成员的消歧方式。
5. **多继承内存拼接与指针偏移**：用实测地址验证三个基类指针为什么不等，看清一个对象如何同时拥有三种身份。

## 一、继承权限：编译期划定的可见性边界

在讨论多态和内存布局之前，先要明确派生类能看到基类的哪些成员。这一层规则完全在编译期检查，不产生额外运行开销。

基类成员有 `public`、`protected`、`private` 三种访问级别，继承本身也有这三种方式。两者的组合遵循一个简单规律：基类的 `private` 成员对派生类始终不可见；其余成员在派生类中的权限，取“原权限”与“继承方式”里更严格的那一个。

```data title="三种继承方式对基类成员权限的映射" note="基类 private 成员在任何继承方式下都无法被派生类直接访问，只能通过基类接口读写。"
基类原权限 | public 继承 | protected 继承 | private 继承
public | public | protected | private
protected | protected | protected | private
private | 不可访问 | 不可访问 | 不可访问
```

日常工程中，绝大多数场景使用的都是 `public` 继承，用来表达“派生类是一个基类（is-a）”的关系。需要注意的是，使用 `class` 定义派生类时，如果省略了继承关键字，默认是 `private` 继承。

在多继承中，这个默认规则很容易埋坑。比如 `class OnlineOrder : public Payment, Order` 里，第二个基类 `Order` 前漏掉了 `public`，编译器就会悄悄按 `private` 继承处理。最稳妥的习惯是每个基类前都显式写出继承方式。

## 二、单继承与多态：用基类指针统一调度不同服务

理清了成员可见性，接下来看如何用统一的基类接口驱动不同服务。我们封装一个 `Server` 基类，保存 `m_name` 和 `m_port` 两个私有成员，再派生出 `HttpServer` 和 `EchoServer`。

`HttpServer` 重写了 `start()` 和 `handle()`；`EchoServer` 只重写了 `handle()`（超长时截断回显），直接复用基类的 `start()`。

```cpp
class Server {
private:
    std::string m_name;
    uint16_t m_port;

public:
    Server(const std::string& name, uint16_t port)
        : m_name(name), m_port(port) {}

    virtual ~Server() = default;

    virtual void start() const {
        std::cout << "启动 " << m_name << ", 监听 " << m_port << "\n";
    }

    virtual std::string handle(const std::string& url) const {
        return "基类无法处理请求";
    }

    std::string get_name() const { return m_name; }
    uint16_t get_port() const { return m_port; }
};
```

当外部调度函数 `run_all(Server* servers[], int n)` 遍历基类指针数组时，编译器在编译期并不知道 `servers[i]` 实际指向 `HttpServer` 还是 `EchoServer`。

因为 `start()` 和 `handle()` 被声明为 `virtual`，每个含虚函数的对象头部都会隐藏一个指向虚函数表的指针 `vptr`。运行到 `servers[i]->handle("/index.html")` 时，程序先通过对象里的 `vptr` 找到实际类型对应的虚函数表，再取出对应的函数地址执行。

写这套结构时，有两条值得养成习惯的底线：

- **派生类重写虚函数时务必加 `override`**：一旦漏写 `const`、拼错函数名或参数类型对不上，编译器会直接报错，避免“以为重写了、其实隐藏了”的静默故障。
- **多态基类务必声明虚析构函数**：写上 `virtual ~Server() = default;` 后，即便将来通过 `delete basePtr` 释放堆上的派生类对象，也能先调用派生类析构函数，再调用基类析构函数，避免资源泄漏。

## 三、对象切片：为什么按值拷贝会让多态失效

既然 `servers[i]->handle(...)` 能准确找到派生类实现，回到开篇的第一个反差：为什么把 `HttpServer` 按值赋给 `Server copy = http;` 之后，调用 `copy.handle("/index.html")` 却返回了基类的 `"基类无法处理请求"`？

问题出在“按值构造”这一步。`Server copy = http;` 调用的是 `Server` 的拷贝构造函数，编译器只为 `copy` 分配了 `Server` 大小的空间。

拷贝过程中，`http` 身上属于 `Server` 的那部分数据（`m_name` 和 `m_port`）被复制了过去，而 `HttpServer` 特有的 `m_doc_root` 直接被裁掉了。更关键的是，`copy` 本身就是一个纯粹的 `Server` 对象，它头部的 `vptr` 指向的是 `Server` 的虚函数表，而不是 `HttpServer` 的虚函数表。

```sketch title="基类指针保留多态，值拷贝触发对象切片" note="指针调度通过原对象的 vptr 查虚表；值拷贝会裁掉派生类成员并把 vptr 重置为基类。"
<svg viewBox="0 0 704 226">
  <rect class="panel" x="0" y="0" width="344" height="226" rx="12"/>
  <text class="caps" x="16" y="26">POINTER DISPATCH</text>
  <g class="node blue"><rect x="16" y="56" width="100" height="34" rx="4"/><text class="mid" x="66" y="73">Server* p</text></g>
  <path class="edge" d="M116 73 H156" marker-end="url(#arrow)"/>
  <rect class="window" x="162" y="40" width="166" height="146" rx="8"/>
  <text class="small" x="174" y="58">HttpServer 原对象</text>
  <g class="node violet"><rect x="174" y="68" width="142" height="30" rx="4"/><text class="small mid" x="245" y="83">vptr -&gt; HttpServer</text></g>
  <g class="node plain"><rect x="174" y="104" width="142" height="30" rx="4"/><text class="small mid" x="245" y="119">m_name / m_port</text></g>
  <g class="node teal"><rect x="174" y="140" width="142" height="30" rx="4"/><text class="small mid" x="245" y="155">m_doc_root</text></g>
  <text class="small" x="16" y="208">p-&gt;handle() 查虚表 -&gt; HttpServer::handle</text>

  <rect class="panel" x="360" y="0" width="344" height="226" rx="12"/>
  <text class="caps" x="376" y="26">OBJECT SLICING</text>
  <g class="node clay"><rect x="376" y="56" width="106" height="34" rx="4"/><text class="mid" x="429" y="73">Server copy</text></g>
  <path class="edge hot" d="M482 73 H518" marker-end="url(#arrow)"/>
  <rect class="window" x="524" y="40" width="164" height="106" rx="8"/>
  <text class="small" x="536" y="58">Server 值副本</text>
  <g class="node clay"><rect x="536" y="68" width="140" height="30" rx="4"/><text class="small mid" x="606" y="83">vptr -&gt; Server</text></g>
  <g class="node plain"><rect x="536" y="104" width="140" height="30" rx="4"/><text class="small mid" x="606" y="119">m_name / m_port</text></g>
  <rect class="window" x="536" y="154" width="140" height="28" rx="4"/>
  <text class="small accent mid" x="606" y="168">m_doc_root 被切掉</text>
  <text class="small accent" x="376" y="208">copy.handle() 无多态 -&gt; Server::handle</text>
</svg>
<svg viewBox="0 0 340 468">
  <rect class="panel" x="0" y="0" width="340" height="226" rx="12"/>
  <text class="caps" x="16" y="26">POINTER DISPATCH</text>
  <g class="node blue"><rect x="16" y="56" width="96" height="34" rx="4"/><text class="mid" x="64" y="73">Server* p</text></g>
  <path class="edge" d="M112 73 H152" marker-end="url(#arrow)"/>
  <rect class="window" x="158" y="40" width="166" height="146" rx="8"/>
  <text class="small" x="170" y="58">HttpServer 原对象</text>
  <g class="node violet"><rect x="170" y="68" width="142" height="30" rx="4"/><text class="small mid" x="241" y="83">vptr -&gt; HttpServer</text></g>
  <g class="node plain"><rect x="170" y="104" width="142" height="30" rx="4"/><text class="small mid" x="241" y="119">m_name / m_port</text></g>
  <g class="node teal"><rect x="170" y="140" width="142" height="30" rx="4"/><text class="small mid" x="241" y="155">m_doc_root</text></g>
  <text class="small" x="16" y="208">p-&gt;handle() 查虚表 -&gt; HttpServer::handle</text>

  <rect class="panel" x="0" y="242" width="340" height="226" rx="12"/>
  <text class="caps" x="16" y="268">OBJECT SLICING</text>
  <g class="node clay"><rect x="16" y="298" width="102" height="34" rx="4"/><text class="mid" x="67" y="315">Server copy</text></g>
  <path class="edge hot" d="M118 315 H154" marker-end="url(#arrow)"/>
  <rect class="window" x="160" y="282" width="164" height="106" rx="8"/>
  <text class="small" x="172" y="300">Server 值副本</text>
  <g class="node clay"><rect x="172" y="310" width="140" height="30" rx="4"/><text class="small mid" x="242" y="325">vptr -&gt; Server</text></g>
  <g class="node plain"><rect x="172" y="346" width="140" height="30" rx="4"/><text class="small mid" x="242" y="361">m_name / m_port</text></g>
  <rect class="window" x="172" y="396" width="140" height="28" rx="4"/>
  <text class="small accent mid" x="242" y="410">m_doc_root 被切掉</text>
  <text class="small accent" x="16" y="450">copy.handle() 无多态 -&gt; Server::handle</text>
</svg>
```

这就是 C++ 里典型的对象切片现象。因此，只要函数需要保留多态行为，参数或容器元素必须持有基类指针（`Server*`、智能指针）或基类引用（`Server&`），而不能按值传递基类对象。

## 四、多继承的构造次序与同名成员歧义

单继承解决的是单一职责扩展，但现实中的服务往往同时具备多种独立能力。比如 `FileServer` 既是一个 `Server`，又需要日志能力 `ILogger` 和编解码能力 `ICodec`：

```cpp
class FileServer : public Server, public ILogger, public ICodec {
private:
    std::string m_log_path;
public:
    FileServer(const std::string& name, uint16_t port,
               int logLevel, int codecLevel, const std::string& logPath)
        : Server(name, port), ILogger(logLevel), ICodec(codecLevel), m_log_path(logPath) {
        ILogger::m_level = 3;
    }
};
```

面对多继承，最先需要确认的两个问题是“按什么顺序建和拆”以及“名字撞车怎么办”。

### 1. 构造按声明顺序，析构严格相反

多继承对象的构造顺序完全由**类定义时继承列表的书写顺序**决定，与构造函数初始化列表里写的先后无关。析构顺序则像出栈一样严格反过来。

```sketch title="FileServer 的构造与析构次序严格对称" note="构造顺序由继承列表 public Server, public ILogger, public ICodec 决定，与初始化列表书写顺序无关。"
<svg viewBox="0 0 704 196">
  <rect class="panel" x="0" y="0" width="704" height="196" rx="12"/>
  <text class="caps" x="24" y="28">CONSTRUCTION (TOP) -&gt; DESTRUCTION (BOTTOM)</text>

  <text class="small b" x="24" y="68">构造</text>
  <g class="node blue"><rect x="68" y="48" width="128" height="36" rx="4"/><text class="small mid" x="132" y="66">1. 构造 Server</text></g>
  <path class="edge" d="M196 66 H220" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="224" y="48" width="128" height="36" rx="4"/><text class="small mid" x="288" y="66">2. 构造 ILogger</text></g>
  <path class="edge" d="M352 66 H376" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="380" y="48" width="128" height="36" rx="4"/><text class="small mid" x="444" y="66">3. 构造 ICodec</text></g>
  <path class="edge" d="M508 66 H532" marker-end="url(#arrow)"/>
  <g class="node violet"><rect x="536" y="48" width="144" height="36" rx="4"/><text class="small b mid" x="608" y="66">4. 构造 FileServer</text></g>

  <path class="edge dash" d="M608 84 V120" marker-end="url(#arrow)"/>
  <text class="small mute" x="618" y="106">作用域结束</text>

  <text class="small b accent" x="24" y="144">析构</text>
  <g class="node blue"><rect x="68" y="124" width="128" height="36" rx="4"/><text class="small mid" x="132" y="142">8. 析构 Server</text></g>
  <path class="edge" d="M224 142 H200" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="224" y="124" width="128" height="36" rx="4"/><text class="small mid" x="288" y="142">7. 析构 ILogger</text></g>
  <path class="edge" d="M380 142 H356" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="380" y="124" width="128" height="36" rx="4"/><text class="small mid" x="444" y="142">6. 析构 ICodec</text></g>
  <path class="edge" d="M536 142 H512" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="536" y="124" width="144" height="36" rx="4"/><text class="small b mid" x="608" y="142">5. 析构 FileServer</text></g>
</svg>
<svg viewBox="0 0 340 272">
  <rect class="panel" x="0" y="0" width="340" height="272" rx="12"/>
  <text class="caps" x="16" y="26">CONSTRUCT -&gt; DESTRUCT</text>

  <text class="small b" x="16" y="50">构造（自上而下）</text>
  <g class="node blue"><rect x="16" y="60" width="144" height="34" rx="4"/><text class="small mid" x="88" y="77">1. 构造 Server</text></g>
  <path class="edge" d="M88 94 V108" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="16" y="112" width="144" height="34" rx="4"/><text class="small mid" x="88" y="129">2. 构造 ILogger</text></g>
  <path class="edge" d="M88 146 V160" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="16" y="164" width="144" height="34" rx="4"/><text class="small mid" x="88" y="181">3. 构造 ICodec</text></g>
  <path class="edge" d="M88 198 V212" marker-end="url(#arrow)"/>
  <g class="node violet"><rect x="16" y="216" width="144" height="34" rx="4"/><text class="small b mid" x="88" y="233">4. 构造 FileServer</text></g>

  <path class="edge dash" d="M160 233 H176" marker-end="url(#arrow)"/>

  <text class="small b accent" x="180" y="50">析构（自下而上）</text>
  <g class="node blue"><rect x="180" y="60" width="144" height="34" rx="4"/><text class="small mid" x="252" y="77">8. 析构 Server</text></g>
  <path class="edge" d="M252 112 V98" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="180" y="112" width="144" height="34" rx="4"/><text class="small mid" x="252" y="129">7. 析构 ILogger</text></g>
  <path class="edge" d="M252 164 V150" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="180" y="164" width="144" height="34" rx="4"/><text class="small mid" x="252" y="181">6. 析构 ICodec</text></g>
  <path class="edge" d="M252 216 V202" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="180" y="216" width="144" height="34" rx="4"/><text class="small b mid" x="252" y="233">5. 析构 FileServer</text></g>
</svg>
```

把初始化列表顺序刻意打乱再打开 `-Wall -Wextra` 编译，编译器会直接发出重排警告，提醒你实际执行顺序依然服从类声明时的基类顺序。

### 2. 同名成员歧义与作用域消解

在练习中，我们故意给 `ILogger` 和 `ICodec` 都定义了 `protected` 成员 `int m_level` 以及函数 `int get_level() const`。

如果在 `FileServer` 内部直接写 `m_level = 3;` 或 `get_level()`，编译器会立刻报错，提示引用存在歧义（ambiguous）。原因很直观：在 `FileServer` 内部同时存在两份独立的 `m_level`，编译器无法猜测你要改哪一份。

解决方法是用作用域限定符显式指明来源：`ILogger::m_level = 3;` 或 `ICodec::get_level()`。这里还要注意一个前提：基类的 `m_level` 必须是 `protected` 而非 `private`，否则即便写了 `ILogger::`，依然会被访问权限挡在外面。

## 五、多继承内存拼接：为什么三个基类指针地址不同

解决完构造次序和同名冲突，最后来看开篇留下的第二个反差。在 `check_identities(FileServer& fs)` 中，我们把同一个对象 `fs` 的地址分别赋给三种基类指针：

```cpp
void check_identities(FileServer& fs) {
    Server*  s = &fs;
    ILogger* l = &fs;
    ICodec*  c = &fs;
    std::cout << s << " " << l << " " << c << "\n";
}
```

在 64 位 Linux（g++）下实际运行，打印出的三个地址如下：

- `Server* s`：`0x7ffe1e187720`（偏移 `+0 B`）
- `ILogger* l`：`0x7ffe1e187750`（偏移 `+48 B`）
- `ICodec* c`：`0x7ffe1e187760`（偏移 `+64 B`）

三个指针明明来自同一个 `&fs`，为什么地址却相差了 48 字节和 16 字节？把 `FileServer` 在内存里的排布画出来，数字立刻严丝合缝。

```sketch title="FileServer 在内存中依次拼接三个基类子对象，向上转型自动偏移" note="实测环境：x86_64 Linux，g++ C++17。std::string 占 32 字节，虚表指针 vptr 占 8 字节，按 8 字节对齐。"
<svg viewBox="0 0 704 224">
  <rect class="panel" x="0" y="0" width="704" height="224" rx="12"/>
  <text class="caps" x="24" y="28">FILESERVER MEMORY LAYOUT</text>

  <g class="node blue"><rect x="24" y="46" width="96" height="30" rx="4"/><text class="small mid" x="72" y="61">Server* s</text></g>
  <path class="edge" d="M36 76 V104" marker-end="url(#arrow)"/>

  <g class="node teal"><rect x="256" y="46" width="100" height="30" rx="4"/><text class="small mid" x="306" y="61">ILogger* l</text></g>
  <path class="edge" d="M268 76 V104" marker-end="url(#arrow)"/>

  <g class="node orange"><rect x="388" y="46" width="96" height="30" rx="4"/><text class="small mid" x="436" y="61">ICodec* c</text></g>
  <path class="edge" d="M400 76 V104" marker-end="url(#arrow)"/>

  <g class="node blue">
    <rect x="24" y="108" width="230" height="58" rx="4"/>
    <text class="b mid" x="139" y="128">Server 子对象 (48 B)</text>
    <text class="small mid" x="139" y="149">vptr(8) + m_name(32) + m_port(2+6)</text>
  </g>
  <g class="node teal">
    <rect x="256" y="108" width="130" height="58" rx="4"/>
    <text class="b mid" x="321" y="128">ILogger (16 B)</text>
    <text class="small mid" x="321" y="149">vptr(8) + m_level(8)</text>
  </g>
  <g class="node orange">
    <rect x="388" y="108" width="130" height="58" rx="4"/>
    <text class="b mid" x="453" y="128">ICodec (16 B)</text>
    <text class="small mid" x="453" y="149">vptr(8) + m_level(8)</text>
  </g>
  <g class="node violet">
    <rect x="520" y="108" width="160" height="58" rx="4"/>
    <text class="b mid" x="600" y="128">FileServer 自身</text>
    <text class="small mid" x="600" y="149">m_log_path (32 B)</text>
  </g>

  <text class="mono small" x="24" y="192">+0 B (..720)</text>
  <text class="mono small" x="256" y="192">+48 B (..750)</text>
  <text class="mono small" x="388" y="192">+64 B (..760)</text>
  <text class="mono small" x="520" y="192">+80 B</text>
</svg>
<svg viewBox="0 0 340 344">
  <rect class="panel" x="0" y="0" width="340" height="344" rx="12"/>
  <text class="caps" x="16" y="26">FILESERVER MEMORY LAYOUT</text>

  <text class="small b" x="16" y="68">s -&gt;</text>
  <g class="node blue">
    <rect x="54" y="42" width="206" height="54" rx="4"/>
    <text class="small b mid" x="157" y="61">Server 子对象 (48 B)</text>
    <text class="small mid" x="157" y="80">vptr(8) + m_name(32) + m_port</text>
  </g>
  <text class="mono small" x="268" y="68">+0 B</text>

  <text class="small b" x="16" y="136">l -&gt;</text>
  <g class="node teal">
    <rect x="54" y="110" width="206" height="54" rx="4"/>
    <text class="small b mid" x="157" y="129">ILogger 子对象 (16 B)</text>
    <text class="small mid" x="157" y="148">vptr(8) + m_level(4+4)</text>
  </g>
  <text class="mono small" x="268" y="136">+48 B</text>

  <text class="small b" x="16" y="204">c -&gt;</text>
  <g class="node orange">
    <rect x="54" y="178" width="206" height="54" rx="4"/>
    <text class="small b mid" x="157" y="197">ICodec 子对象 (16 B)</text>
    <text class="small mid" x="157" y="216">vptr(8) + m_level(4+4)</text>
  </g>
  <text class="mono small" x="268" y="204">+64 B</text>

  <g class="node violet">
    <rect x="54" y="246" width="206" height="54" rx="4"/>
    <text class="small b mid" x="157" y="265">FileServer 自身 (32 B)</text>
    <text class="small mid" x="157" y="284">m_log_path (32 B)</text>
  </g>
  <text class="mono small" x="268" y="272">+80 B</text>

  <text class="small mute" x="16" y="324">实测地址：..720 / ..750 / ..760</text>
</svg>
```

每块子对象的大小可以逐字节对上：

- `Server` 子对象：1 个虚表指针（8 B）+ `std::string m_name`（libstdc++ 下占 32 B）+ `uint16_t m_port`（2 B 补齐到 8 B），合计 48 B。
- `ILogger` 子对象：1 个虚表指针（8 B）+ `int m_level`（4 B 补齐到 8 B），合计 16 B，因此起始地址比 `s` 往后挪了 48 B。
- `ICodec` 子对象：同样是 1 个虚表指针加 1 个 `int`，合计 16 B，因此起始地址再往后挪 16 B（总偏移 64 B）。

当把 `&fs` 转成 `ILogger*` 时，编译器会自动加上 `+48` 字节的偏移，让 `l` 恰好指向 `ILogger` 子对象的开头。这样，任何只认识 `ILogger*` 的函数拿到 `l` 之后，都能照常从 `l` 偏移 `+0` 处取虚表、从偏移 `+8` 处读 `m_level`，完全不需要知道它外面还套着一个 `FileServer`。

## 小结

回到开篇的两个反差，现在可以用一句话收拢：

- `Server*` 能触发多态而 `Server copy = http` 不能，是因为指针保留了原对象完整的内存和派生类 `vptr`，值拷贝则切掉了派生类部分并把 `vptr` 重置为基类。
- 指向同一个 `FileServer` 的三个基类指针地址各不相同，是因为多继承在内存中按声明顺序依次拼接了各基类子对象，向上转型时编译器会自动调整指针偏移，使每一份基类视图都自洽。

下次再写带继承层次的类时，记住四条检查动作即可：基类虚函数配虚析构、派生类重写加 `override`、多态传递用指针或引用避免切片、多继承遇到同名成员显式加基类作用域。
