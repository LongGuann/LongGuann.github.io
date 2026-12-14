---
title: "C++ 异常处理与资源安全：从设备映射清理到自定义 TCP 异常体系"
description: "以 Linux framebuffer 的 open/mmap 异常清理与 TcpConnection 自定义异常体系为例，系统拆解 try/catch 栈展开、errno 保护、std::exception 继承规范、构造析构异常边界与高频面试考点。"
date: 2026-12-14
tag: "C++"
tags:
  - "C++"
  - "异常处理"
  - "RAII"
  - "网络编程"
---

在 Linux C++ 系统编程里，打开设备或建立网络连接几乎都是多步串联：打开帧缓冲设备需要先 `open` 再 `mmap`；建立 TCP 连接需要先校验地址，再 `inet_pton`、`socket`、`connect`。每一步都可能失败，而且后一步失败时，前一步申请的操作系统资源必须立刻归还。

刚开始引入 `try / catch` 时，很容易写出两类有隐患的代码：一种是把 `open` 和 `mmap` 拆进两个独立的 `try` 块，结果 `open` 失败被吞掉后代码继续执行 `mmap`；另一种是发现 `connect` 失败后先调用 `close(fd)` 再抛异常，却在无意间把真实的系统错误码 `errno` 冲掉了。

这些问题的根源是同一条工程原则：**异常处理不只是把错误往外抛，而是要保证控制流在任意失败点跳转时，已分配资源不泄漏、错误上下文不失真、异常类型可分层处理**。

下文按五个步骤依次展开这条异常安全链条：

1. **多步系统调用的异常基线**：以 Linux LCD 设备 `open` + `mmap` 为例，厘清 `try` 块作用域边界与失败清理路径。
2. **自定义异常体系设计**：从 `TcpException` 继承 `std::exception` 讲起，拆解分层异常、`what()` 签名规范与 `catch` 匹配次序。
3. **TCP 连接类的异常安全落地**：结合 `TcpConnection::connect` 的四步检查，解析 `errno` 保存时机与非拷贝 RAII 封装。
4. **栈展开与构造/析构异常红线**：对比手动 `catch` 清理与 RAII 自动栈展开，明确构造函数与析构函数抛异常的底层后果。
5. **异常安全分级与高频面试考点**：收拢四级异常安全保证，以及 `noexcept`、`throw;` 重抛与零成本异常模型等核心追问。

## 一、多步系统调用的异常基线：以 `open` 与 `mmap` 为例

操作 Linux 帧缓冲屏幕 `/dev/fb0` 时，程序需要依次完成打开设备文件和内存映射两个系统调用。这段看似简短的代码里，暗藏四个初学者最常踩的细节：

- **打开标志用 `O_RDWR` 而非 `O_CREAT`**：`/dev/fb0` 是内核已注册的设备节点，不需要也不应该用创建普通文件的 `O_CREAT`。
- **`mmap` 不需要预先 `new` 缓冲区**：内核会直接分配虚拟地址映射并返回首地址，手动 `new` 出来的内存与 `mmap` 毫无关系。
- **`mmap` 失败的返回值是 `MAP_FAILED`**：它本质上是 `(void*)-1`，不是 `nullptr`。如果用 `if (!fb_ptr)` 判断，映射失败时会直接漏判。
- **`open` 与 `mmap` 必须放进同一套异常处理作用域**：把 `int fd_` 声明在 `try` 之前，两个步骤串在同一个 `try` 块内；一旦 `open` 成功而 `mmap` 失败，跳入 `catch` 时凭 `fd_ >= 0` 关闭设备文件，防止文件描述符泄漏。

完整的基线实现如下：

```cpp
int main() {
    int fd_ = ::open("/dev/fb0", O_RDWR);
    try {
        if (fd_ < 0) {
            throw std::runtime_error(std::string("open file failed: ") + std::strerror(errno));
        }

        constexpr std::size_t map_size = 800 * 480 * 4;
        void* fb_ptr = ::mmap(nullptr, map_size, PROT_READ | PROT_WRITE, MAP_SHARED, fd_, 0);
        if (fb_ptr == MAP_FAILED) {
            throw std::runtime_error(std::string("mmap failed: ") + std::strerror(errno));
        }

        // 正常使用 fb_ptr 后，按申请的逆序释放
        ::munmap(fb_ptr, map_size);
        fb_ptr = MAP_FAILED;
        ::close(fd_);
        fd_ = -1;
    } catch (const std::exception& e) {
        std::cerr << "catch error: " << e.what() << '\n';
        if (fd_ >= 0) {
            ::close(fd_);
            fd_ = -1;
        }
        return 1;
    }
    return 0;
}
```

把三条执行路径画出来，就能清楚看出 `fd_ >= 0` 这条守卫条件承担的分流作用：

```sketch title="open 与 mmap 串联流程的三条执行与清理路径" note="只有 open 成功、mmap 失败时，catch 块才需要执行 ::close(fd_)；正常流程按逆序释放。"
<svg viewBox="0 0 704 228">
  <rect class="panel" x="0" y="0" width="704" height="228" rx="12"/>
  <text class="caps" x="24" y="28">OPEN + MMAP · EXECUTION AND CLEANUP PATHS</text>

  <g class="node blue"><rect x="24" y="54" width="132" height="40" rx="6"/><text class="mono mid" x="90" y="74">::open(O_RDWR)</text></g>
  <path class="edge" d="M156 74 H214" marker-end="url(#arrow)"/>
  <text class="small mid" x="185" y="64">fd &gt;= 0</text>

  <g class="node blue"><rect x="218" y="54" width="128" height="40" rx="6"/><text class="mono mid" x="282" y="74">::mmap(...)</text></g>
  <path class="edge" d="M346 74 H404" marker-end="url(#arrow)"/>
  <text class="small mid" x="375" y="64">!= MAP_FAILED</text>

  <g class="node teal"><rect x="408" y="54" width="272" height="40" rx="6"/><text class="mid" x="544" y="74">正常操作 → munmap → close</text></g>

  <path class="edge hot" d="M90 94 V142" marker-end="url(#arrow)"/>
  <text class="accent small" x="98" y="122">fd &lt; 0 抛异常</text>
  <g class="node plain"><rect x="24" y="146" width="166" height="58" rx="6"/><text class="b mid" x="107" y="166">catch 块（路径 A）</text><text class="small mid" x="107" y="186">fd_ == -1，无需 close</text></g>

  <path class="edge hot" d="M282 94 V142" marker-end="url(#arrow)"/>
  <text class="accent small" x="290" y="122">MAP_FAILED 抛异常</text>
  <g class="node clay"><rect x="218" y="146" width="212" height="58" rx="6"/><text class="b mid" x="324" y="166">catch 块（路径 B）</text><text class="small mid" x="324" y="186">fd_ &gt;= 0，必须 ::close(fd_)</text></g>

  <g class="node violet"><rect x="454" y="146" width="226" height="58" rx="6"/><text class="b mid" x="567" y="166">验证要点</text><text class="small mid" x="567" y="186">可传 map_size = 0 实测路径 B</text></g>
</svg>
<svg viewBox="0 0 340 318">
  <rect class="panel" x="0" y="0" width="340" height="318" rx="12"/>
  <text class="caps" x="16" y="26">OPEN + MMAP 三条执行路径</text>

  <g class="node blue"><rect x="16" y="42" width="144" height="36" rx="6"/><text class="mono small mid" x="88" y="60">::open(O_RDWR)</text></g>
  <path class="edge" d="M160 60 H188" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="192" y="42" width="132" height="36" rx="6"/><text class="mono small mid" x="258" y="60">::mmap(...)</text></g>

  <path class="edge" d="M258 78 V106" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="16" y="110" width="308" height="38" rx="6"/><text class="small mid" x="170" y="129">成功：使用显存 → munmap → close</text></g>

  <g class="node plain"><rect x="16" y="164" width="308" height="44" rx="6"/><text class="b small mid" x="170" y="180">路径 A：open 失败（fd &lt; 0）</text><text class="small mid" x="170" y="198">进 catch 打印错误，不调用 close</text></g>

  <g class="node clay"><rect x="16" y="222" width="308" height="48" rx="6"/><text class="b small mid" x="170" y="240">路径 B：mmap 失败（MAP_FAILED）</text><text class="small mid" x="170" y="258">进 catch 检测到 fd &gt;= 0，立即 close(fd)</text></g>

  <text class="small" x="16" y="296">宿主机无 /dev/fb0 时默认触发路径 A。</text>
</svg>
```

在普通 Linux 宿主机上直接编译运行（没有 `/dev/fb0` 设备时），程序会准确走通路径 A 并输出 `catch error: open file failed`；如果把设备路径临时换成普通可读文件并把 `map_size` 设为 `0`，则可以完整验证路径 B 中 `::close(fd_)` 的兜底清理。

## 二、自定义异常体系设计：继承 `std::exception` 与分层捕获

像 `open` + `mmap` 这样只抛一个 `std::runtime_error`，虽然能把错误信息打出来，但调用方只能看到一段纯文本，很难按失败原因分别做不同处理。

放到网络编程里，这种局限会立刻放大。比如建立 TCP 连接时，**参数格式写错**应该直接返回提示给上层，而**目标端口暂时拒绝连接**则可能需要记录错误码并触发重试。如果全抛同一个 `std::runtime_error`，调用方就没法在类型层面区分它们。

解决办法是设计一套继承自标准库 `std::exception` 的轻量异常层级：

```cpp
// 1. 自定义 TCP 异常基类
class TcpException : public std::exception {
public:
    TcpException(const std::string& msg, int err_code = 0)
        : err_code_(err_code),
          full_msg_(err_code != 0
                        ? msg + " (errno=" + std::to_string(err_code) + ": " + std::strerror(err_code) + ")"
                        : msg) {}

    const char* what() const noexcept override {
        return full_msg_.c_str();
    }

    int err_code() const noexcept { return err_code_; }

private:
    int err_code_;
    std::string full_msg_;
};

// 2. 按故障阶段细分的派生异常类（C++11 继承构造函数）
class InvalidAddressException : public TcpException {
public:
    using TcpException::TcpException;
};

class SocketCreateException : public TcpException {
public:
    using TcpException::TcpException;
};

class ConnectFailedException : public TcpException {
public:
    using TcpException::TcpException;
};
```

这套设计里藏着四个必须严格遵守的 C++ 规范：

1. **公有继承 `std::exception`**：绝不抛裸整数（`throw -1;`）或裸字符串（`throw "err";`）。继承 `std::exception` 既能让调用方精准捕获具体子类，也能被框架层的 `catch (const std::exception& e)` 统一兜底。
2. **`what()` 必须写全 `const noexcept override`**：标准库基类声明的是 `virtual const char* what() const noexcept;`。少写 `const` 会导致签名不同变成隐藏而非重写；少写 `noexcept` 则会在编译期因异常说明更宽松而直接报错。
3. **用 `using TcpException::TcpException;` 复用构造**：C++11 引入的继承构造函数语法，让不需要新增字段的派生异常类无需手写重复的转发构造。
4. **捕获必须遵循“派生类在前、基类在后”与 `const` 引用**：异常匹配按 `catch` 出现顺序从上到下尝试。如果把 `catch (const TcpException&)` 写在前面，所有子类都会被它提前截走，后面的细分分支永远变成死代码；如果写成按值捕获 `catch (TcpException e)`，则会触发**对象切片（Object Slicing）**，派生类信息丢失，多态行为随之失效。

```sketch title="自定义异常的继承层级与 catch 顺序对照" note="异常匹配按从上到下的静态顺序进行，且必须按 const 引用捕获以保留多态并避免拷贝。"
<svg viewBox="0 0 704 238">
  <rect class="panel" x="0" y="0" width="340" height="238" rx="12"/>
  <text class="caps" x="20" y="28">异常继承体系（IS-A）</text>
  <g class="node plain"><rect x="92" y="42" width="156" height="32" rx="6"/><text class="mono mid" x="170" y="58">std::exception</text></g>
  <path class="edge" d="M170 96 V76" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="82" y="96" width="176" height="34" rx="6"/><text class="mono mid" x="170" y="113">TcpException</text></g>

  <path class="edge" d="M68 164 V146 H272 V164"/>
  <path class="edge" d="M170 164 V132" marker-end="url(#arrow)"/>

  <g class="node teal"><rect x="16" y="164" width="102" height="54" rx="6"/><text class="small b mid" x="67" y="184">InvalidAddress</text><text class="small mid" x="67" y="204">地址/端口非法</text></g>
  <g class="node teal"><rect x="122" y="164" width="96" height="54" rx="6"/><text class="small b mid" x="170" y="184">SocketCreate</text><text class="small mid" x="170" y="204">socket 失败</text></g>
  <g class="node teal"><rect x="222" y="164" width="102" height="54" rx="6"/><text class="small b mid" x="273" y="184">ConnectFailed</text><text class="small mid" x="273" y="204">connect 失败</text></g>

  <rect class="panel" x="364" y="0" width="340" height="238" rx="12"/>
  <text class="caps" x="384" y="28">CATCH 顺序与绑定规则</text>
  <g class="node teal"><rect x="384" y="44" width="300" height="32" rx="5"/><text class="mono small mid" x="534" y="60">1. catch (const ConnectFailedException&amp;)</text></g>
  <path class="edge" d="M534 76 V90" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="384" y="92" width="300" height="32" rx="5"/><text class="mono small mid" x="534" y="108">2. catch (const TcpException&amp;)</text></g>
  <path class="edge" d="M534 124 V138" marker-end="url(#arrow)"/>
  <g class="node plain"><rect x="384" y="140" width="300" height="32" rx="5"/><text class="mono small mid" x="534" y="156">3. catch (const std::exception&amp;)</text></g>

  <g class="node clay"><rect x="384" y="186" width="300" height="36" rx="5"/><text class="small mid" x="534" y="204">反例：基类写在前会遮蔽子类；按值捕获会切片</text></g>
</svg>
<svg viewBox="0 0 340 318">
  <rect class="panel" x="0" y="0" width="340" height="148" rx="12"/>
  <text class="caps" x="16" y="26">TCP 异常继承层级</text>
  <g class="node plain"><rect x="86" y="38" width="168" height="28" rx="5"/><text class="mono small mid" x="170" y="52">std::exception</text></g>
  <path class="edge" d="M170 78 V68" marker-end="url(#arrow)"/>
  <g class="node blue"><rect x="86" y="78" width="168" height="28" rx="5"/><text class="mono small mid" x="170" y="92">TcpException</text></g>
  <text class="small mid" x="170" y="128">派生：InvalidAddress · SocketCreate · ConnectFailed</text>

  <rect class="panel" x="0" y="164" width="340" height="154" rx="12"/>
  <text class="caps" x="16" y="190">CATCH 捕获顺序（先子类后基类）</text>
  <g class="node teal"><rect x="16" y="204" width="308" height="26" rx="5"/><text class="mono small mid" x="170" y="217">1. catch (const ConnectFailedException&amp;)</text></g>
  <g class="node blue"><rect x="16" y="236" width="308" height="26" rx="5"/><text class="mono small mid" x="170" y="249">2. catch (const TcpException&amp;)</text></g>
  <g class="node plain"><rect x="16" y="268" width="308" height="26" rx="5"/><text class="mono small mid" x="170" y="281">3. catch (const std::exception&amp;)</text></g>
</svg>
```

## 三、TCP 连接类的异常安全落地：`errno` 保护与实测路径

把自定义异常体系接入 `TcpConnection` 后，连接建立方法 `connect(ip, port)` 需要按开销从小到大的顺序逐级检查：先关闭旧连接，再校验参数，再解析 IPv4 地址，接着创建套接字，最后发起握手连接。

```cpp
class TcpConnection {
public:
    TcpConnection() = default;
    ~TcpConnection() { close(); }

    TcpConnection(const TcpConnection&) = delete;
    TcpConnection& operator=(const TcpConnection&) = delete;

    void connect(const std::string& ip, std::uint16_t port) {
        close();

        if (ip.empty() || port == 0) {
            throw InvalidAddressException(
                "invalid ip or port: ip=\"" + ip + "\", port=" + std::to_string(port));
        }

        sockaddr_in sock_addr{};
        sock_addr.sin_family = AF_INET;
        sock_addr.sin_port = ::htons(port);

        int pton_ret = ::inet_pton(AF_INET, ip.c_str(), &sock_addr.sin_addr);
        if (pton_ret == 0) {
            throw InvalidAddressException("invalid IPv4 format: " + ip);
        } else if (pton_ret < 0) {
            throw InvalidAddressException("inet_pton failed", errno);
        }

        fd_ = ::socket(AF_INET, SOCK_STREAM, 0);
        if (fd_ < 0) {
            throw SocketCreateException("socket create failed", errno);
        }

        if (::connect(fd_, reinterpret_cast<sockaddr*>(&sock_addr), sizeof(sock_addr)) < 0) {
            int saved_errno = errno; // 先保存 errno，防止 close() 覆写
            close();                 // 释放已申请的 fd
            throw ConnectFailedException(
                "connect to " + ip + ":" + std::to_string(port) + " failed",
                saved_errno);
        }
    }

    void close() noexcept {
        if (fd_ >= 0) {
            ::close(fd_);
            fd_ = -1;
        }
    }

private:
    int fd_ = -1;
};
```

这段实现里有两个在实战中非常关键的设计细节：

1. **为什么把 `inet_pton` 放在 `socket()` 之前**：地址解析是纯用户态计算，不消耗内核资源。如果 IP 格式本身非法，直接在用户态抛 `InvalidAddressException`，连一次无效的 `socket()` / `close()` 系统调用都省掉了。同时，`inet_pton` 返回 `0` 表示字符串不是有效 IP（此时内核不设置 `errno`），返回 `-1` 才表示地址族不支持（此时需读取 `errno`），两者要分开处理。
2. **为什么必须在 `close()` 之前先保存 `errno`**：`errno` 是线程局部全局变量，任何后续系统调用或 I/O 输出（如 `close()`、`std::cout`）都有可能改写它。如果先调 `close()` 再读 `errno` 构造异常，报错信息里很可能出现 `errno=0: Success` 这样的误导信息。

```sketch title="connect 失败时的 errno 保护与资源释放时序" note="严格遵守“先保存 errno → 再关闭 fd → 最后抛出异常”，确保错误码准确且句柄不泄漏。"
<svg viewBox="0 0 704 176">
  <rect class="panel" x="0" y="0" width="704" height="176" rx="12"/>
  <text class="caps" x="24" y="28">CONNECT() &lt; 0 · SAFE CLEANUP SEQUENCE</text>

  <g class="node clay"><rect x="24" y="54" width="136" height="44" rx="6"/><text class="b mid" x="92" y="70">1. ::connect 失败</text><text class="mono small mid" x="92" y="88">errno = 111</text></g>
  <path class="edge" d="M160 76 H188" marker-end="url(#arrow)"/>

  <g class="node violet"><rect x="192" y="54" width="144" height="44" rx="6"/><text class="b mid" x="264" y="70">2. 保存错误码</text><text class="mono small mid" x="264" y="88">saved = errno</text></g>
  <path class="edge" d="M336 76 H364" marker-end="url(#arrow)"/>

  <g class="node orange"><rect x="368" y="54" width="136" height="44" rx="6"/><text class="b mid" x="436" y="70">3. 释放套接字</text><text class="mono small mid" x="436" y="88">close() → fd=-1</text></g>
  <path class="edge" d="M504 76 H532" marker-end="url(#arrow)"/>

  <g class="node teal"><rect x="536" y="54" width="144" height="44" rx="6"/><text class="b mid" x="608" y="70">4. 抛出派生异常</text><text class="mono small mid" x="608" y="88">throw(..., saved)</text></g>

  <text class="small" x="24" y="132">实测连接 127.0.0.1:19999（未监听）：先输出 closed fd=9，再由 catch 精准捕获 ConnectFailedException，code=111 (Connection refused)。</text>
  <text class="small" x="24" y="152">若颠倒步骤 2 与 3，close() 或日志输出可能覆写 errno，导致错误码失真。</text>
</svg>
<svg viewBox="0 0 340 278">
  <rect class="panel" x="0" y="0" width="340" height="278" rx="12"/>
  <text class="caps" x="16" y="26">CONNECT 失败清理时序</text>

  <g class="node clay"><rect x="16" y="42" width="308" height="36" rx="6"/><text class="small mid" x="170" y="60">1. ::connect 返回 -1（errno = 111）</text></g>
  <path class="edge" d="M170 78 V94" marker-end="url(#arrow)"/>

  <g class="node violet"><rect x="16" y="96" width="308" height="36" rx="6"/><text class="small mid" x="170" y="114">2. 立刻 int saved_errno = errno;</text></g>
  <path class="edge" d="M170 132 V148" marker-end="url(#arrow)"/>

  <g class="node orange"><rect x="16" y="150" width="308" height="36" rx="6"/><text class="small mid" x="170" y="168">3. 调用 close() 归还 fd 并置 -1</text></g>
  <path class="edge" d="M170 186 V202" marker-end="url(#arrow)"/>

  <g class="node teal"><rect x="16" y="204" width="308" height="36" rx="6"/><text class="small mid" x="170" y="222">4. 携带 saved_errno 抛出 ConnectFailedException</text></g>

  <text class="small" x="16" y="262">既不泄漏 fd，又完整保留真实系统错误码。</text>
</svg>
```

对上述连接类执行四组测试输入，在 GCC 15.2.0 下编译零警告，实际捕获结果如下：

```data title="TcpConnection 四组异常路径实测结果" note="在未监听 19999 端口的 Linux 环境下运行，所有异常均按预期落入对应派生分支。"
测试输入 | 失败阶段 | 触发异常类型 | 关键输出与清理动作
("", 8080) | 参数校验 | InvalidAddressException | invalid ip or port（未创建 fd）
("127.0.0.1", 0) | 参数校验 | InvalidAddressException | invalid ip or port（未创建 fd）
("999.999.1.1", 8080) | inet_pton | InvalidAddressException | invalid IPv4 format（未创建 fd）
("127.0.0.1", 19999) | ::connect | ConnectFailedException | 先 closed fd=9，再报 errno=111 (Connection refused)
```

## 四、栈展开与构造/析构函数的异常红线

对比前面两个例子，可以发现一个重要变化：在 `open` + `mmap` 的面向过程代码里，必须把 `fd_` 提到 `try` 外面并在 `catch` 里手写 `::close(fd_)`；而在 `TcpConnection` 中，对象退出作用域时无论是否发生异常，**栈展开（Stack Unwinding）**都会自动逆序调用局部对象的析构函数。

这正是 RAII 与异常机制天然互补的地方。只要把底层句柄封装进独立的 RAII 对象，就不再需要在每个 `catch` 块里到处复制清理代码。但把异常和对象生命周期结合起来时，有两条语言级红线必须牢记。

### 1. 构造函数抛异常：自身析构函数不会被调用

如果一个类的构造函数中途抛出异常，C++ 认为**这个对象从未完整构造成功**，因此绝不会调用它自己的析构函数。

但编译器保证会按**声明的逆序**，自动析构那些在异常发生前**已经构造完成的基类子对象和成员变量**。

```sketch title="构造函数中途抛异常时的对象清理边界" note="成员用裸句柄会在抛异常时直接泄漏；成员改用 RAII 包装类后，由栈展开自动释放。"
<svg viewBox="0 0 704 226">
  <rect class="panel" x="0" y="0" width="340" height="226" rx="12"/>
  <text class="caps" x="20" y="28">裸成员句柄 · 构造异常必泄漏</text>
  <g class="node plain"><rect x="20" y="44" width="300" height="34" rx="5"/><text class="small mid" x="170" y="61">1. fd_ = ::open(...) 成功</text></g>
  <path class="edge hot" d="M170 78 V96" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="20" y="98" width="300" height="34" rx="5"/><text class="small mid" x="170" y="115">2. ::mmap(...) 失败 → throw</text></g>
  <path class="edge hot" d="M170 132 V150" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="20" y="152" width="300" height="52" rx="5"/><text class="b small mid" x="170" y="170">~LcdDevice() 不会被调用</text><text class="small mid" x="170" y="190">int fd_ 无析构函数 → 文件描述符泄漏</text></g>

  <rect class="panel" x="364" y="0" width="340" height="226" rx="12"/>
  <text class="caps" x="384" y="28">RAII 成员封装 · 栈展开自动回收</text>
  <g class="node blue"><rect x="384" y="44" width="300" height="34" rx="5"/><text class="small mid" x="534" y="61">1. UniqueFd fd_(::open(...)) 构造完成</text></g>
  <path class="edge" d="M534 78 V96" marker-end="url(#arrow)"/>
  <g class="node orange"><rect x="384" y="98" width="300" height="34" rx="5"/><text class="small mid" x="534" y="115">2. ::mmap(...) 失败 → throw</text></g>
  <path class="edge" d="M534 132 V150" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="384" y="152" width="300" height="52" rx="5"/><text class="b small mid" x="534" y="170">虽不调 ~LcdDevice()，但会调 ~UniqueFd()</text><text class="small mid" x="534" y="190">栈展开自动关闭 fd，零泄漏</text></g>
</svg>
<svg viewBox="0 0 340 314">
  <rect class="panel" x="0" y="0" width="340" height="148" rx="12"/>
  <text class="caps" x="16" y="26">裸成员在构造期抛异常 → 泄漏</text>
  <g class="node clay"><rect x="16" y="40" width="308" height="34" rx="5"/><text class="small mid" x="170" y="57">open 成功 → mmap 失败抛异常</text></g>
  <g class="node clay"><rect x="16" y="84" width="308" height="44" rx="5"/><text class="b small mid" x="170" y="100">自身析构不执行</text><text class="small mid" x="170" y="118">裸 int fd_ 无人关闭，直接泄漏</text></g>

  <rect class="panel" x="0" y="164" width="340" height="150" rx="12"/>
  <text class="caps" x="16" y="190">成员用 RAII 类包装 → 自动释放</text>
  <g class="node blue"><rect x="16" y="204" width="308" height="34" rx="5"/><text class="small mid" x="170" y="221">UniqueFd 已构造完成 → mmap 抛异常</text></g>
  <g class="node teal"><rect x="16" y="248" width="308" height="46" rx="5"/><text class="b small mid" x="170" y="264">已构造成员自动逆序析构</text><text class="small mid" x="170" y="282">~UniqueFd() 自动关闭 fd</text></g>
</svg>
```

因此，只要一个类需要管理多个资源，最佳实践不是在构造函数里堆砌 `try / catch`，而是让每个底层资源各自拥有一个极小的 RAII 包装类（如 `UniqueFd`、`std::unique_ptr`），由成员析构函数接管全部异常清理。

### 2. 析构函数绝不能让异常逃逸

从 C++11 起，所有析构函数默认隐式带有 `noexcept(true)`。即使不考虑这一规则，如果在某个异常触发栈展开、正在依次销毁栈上局部对象时，其中一个析构函数又抛出了第二个未捕获异常，C++ 运行时无法同时传播两个活跃异常，会直接调用 **`std::terminate()`** 立即终止整个进程。

因此，像 `TcpConnection::close()` 这样会被析构函数调用的清理函数，应当标记为 `noexcept`，任何清理阶段的异常都必须在析构函数内部捕获并记日志吞掉。

## 五、异常安全分级与高频面试考点

在 C++ 工程与标准库设计中，衡量一段代码“异常安全”程度，通常采用 Abrahams 提出的四级保证：

```data title="C++ 异常安全的四个保证等级" note="日常业务代码至少应达到基本保证；状态切换、容器扩容等关键路径力争强保证；析构与 swap 必须达到不抛异常保证。"
安全等级 | 核心承诺 | 典型示例
无保证（No Guarantee） | 抛异常后可能泄漏资源、对象进入损坏状态 | 裸指针申请后中途抛异常且无清理
基本保证（Basic） | 不泄漏资源，对象仍处于合法可析构状态，但值可能已变 | TcpConnection::connect 失败后关闭 fd 回到未连接态
强保证（Strong） | 事务语义：要么完全成功，要么回滚到调用前的原始状态 | copy-and-swap 赋值、vector 扩容（移动构造为 noexcept）
不抛异常保证（Nothrow） | 承诺永不向外抛异常，标记 noexcept | 析构函数、swap、TcpConnection::close()
```

结合这套体系，面试里围绕 C++ 异常处理最常考的五个问题及答题要点如下：

1. **为什么捕获异常必须用 `const` 引用，而不能按值捕获？**
   按值捕获会带来两个问题：第一，发生**对象切片（Object Slicing）**，派生类独有成员被切掉，`e.what()` 退化为基类版本；第二，多出一次不必要的异常对象拷贝构造。按 `const T&` 捕获既零拷贝又完整保留多态语义。
2. **在 `catch` 块里重新抛出异常时，`throw;` 和 `throw e;` 有什么区别？**
   `throw;` 会原封不动地继续传播**当前正在处理的原始异常对象**，保留其真实动态类型；而 `throw e;` 会按 `e` 的**静态类型**重新拷贝构造一个新异常再抛出。如果当前捕获的是 `catch (const TcpException& e)`，写 `throw e;` 会把原本的 `ConnectFailedException` 切片成基类 `TcpException`，外层再也抓不到派生类。
3. **`noexcept` 除了告诉调用者“不抛异常”，对性能有什么实质影响？**
   至少两点：第一，编译器不需要为 `noexcept` 函数生成栈展开表和清理路径，代码体积更小、优化空间更大；第二，标准库容器（如 `std::vector` 扩容）会在编译期检查 `std::is_nothrow_move_constructible<T>`，只有移动构造标记了 `noexcept`，容器才敢在扩容时移动元素而非退化为昂贵的拷贝。
4. **C++ 异常的“零成本模型（Zero-Cost Exception Model）”是什么意思？**
   现代编译器（Itanium C++ ABI）将正常路径与异常处理表（`.eh_frame` / `.gcc_except_table`）完全分离。**不抛异常的正常执行路径几乎没有额外 CPU 指令开销**，但一旦真正执行 `throw`，运行时需要查表做栈帧回溯与类型匹配，开销比普通 `if` 返回错误码高出几个数量级。因此，异常只应用于真正的**异常路径**（如设备打不开、网络连不上），绝不能用来替代高频正常分支控制流。
5. **什么场景下项目会禁用异常（`-fno-exceptions`），改用什么替代？**
   资源受限的裸机嵌入式系统、内核态代码或对二进制体积与最坏延迟（WCET）极其敏感的实时系统，通常会关闭异常，改用错误码、`std::optional<T>` 或 C++23 的 `std::expected<T, E>` 来显式表达成功值与失败原因。

回到开篇的两个场景：无论是 `/dev/fb0` 的 `open`/`mmap` 清理，还是 `TcpConnection` 的分级异常与 `errno` 保护，核心都不是把代码包进 `try / catch` 了事，而是让资源所有权、错误上下文和异常类型边界一起对齐。把资源交给 RAII，把错误语义交给 `std::exception` 派生体系，系统在面对失败时依然能保持干净和可控。
