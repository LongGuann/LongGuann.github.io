---
title: "C++ 文件流实战：从二进制复制、配置解析到追加日志与文件统计"
description: "围绕二进制分块复制、ConfigLoader 逐行配置解析、FileLogger 追加写日志与 statFile 文件统计四个典型场景，拆解 C++ 文件流的打开模式、gcount 尾块边界与 seekg/tellg 读指针状态机制。"
date: 2026-12-14
tag: "C++"
tags:
  - "C++"
  - "文件流"
  - "fstream"
  - "工程排错"
---

文件读写看起来只有打开、读写、关闭三个动作。但在真实 C++ 工程里，围绕 `<fstream>` 反复出现四类隐蔽故障：目标文件不存在时打开直接失败、二进制复制末尾夹带垃圾字节、重跑程序把历史日志清空，以及统计完文件大小后逐行读出 0 行。

这些故障表面上分散在复制、配置、日志和统计四个环节，根源其实是同一个问题。很多代码把文件流当成无状态的普通函数调用，却忽略了它内部维护的三套状态：**打开模式标志位**、**流状态位与实际读入字节数（`gcount`）**、以及**单一读指针的位置（`seekg`/`tellg`）**。

接下来按四步把这套机制从头理顺：

1. **打开模式与读写分离**：明确 `fstream`、`ifstream`、`ofstream` 的默认标志差异，以及 `ios::binary` 的作用边界。
2. **分块读写与二进制复制**：分析为什么 `getline`、`strlen` 和 `sizeof(buf)` 会破坏数据，用 `read() || gcount() > 0` 处理尾块。
3. **逐行配置解析（`ConfigLoader`）**：拆解空白裁剪、行号对齐、键值切分，以及“未知项警告、格式错中断”的分层容错。
4. **追加日志与文件统计（`FileLogger` / `statFile`）**：用 `ios::app` 保留历史日志，用 `seekg`/`tellg` 准确测算字节数并回拨指针，最后收拢一份工程排错清单。

## 一、打开模式与读写分离：为什么新建文件会打开失败

使用 C++ 文件流的第一道门槛，是默认打开模式。很多初学者习惯统一声明 `std::fstream`，直接调用 `open("test.txt")`，结果文件不存在时静默打开失败。

原因在于三个流类的默认标志并不相同。

```data title="三种标准文件流的默认打开模式与建文件行为" note="仅传路径不传模式参数时的默认行为。"
流类型 | 默认打开模式 | 文件不存在时 | 典型用途
std::ifstream | ios::in | 打开失败（不创建） | 只读配置、只读统计
std::ofstream | ios::out（隐含 trunc） | 自动创建，已存在则清空 | 覆盖写输出文件
std::fstream | ios::in \| ios::out | 打开失败（不创建） | 同时读写已存在文件
```

看清这张表，就能理解为什么工程上提倡**读写分离**：

- 只读文件直接用 `std::ifstream`，语义明确且不会误写。
- 覆盖写入直接用 `std::ofstream`，文件不存在时自动创建。
- 需要追加写入时，显式传入 `std::ios::out | std::ios::app`。
- 如果确需使用 `std::fstream` 创建或重置文件，必须显式写全 `std::ios::out | std::ios::trunc`。

另一个容易踩坑的边界是**父目录是否存在**。`std::ofstream` 可以自动创建不存在的文件，但不会自动创建不存在的父目录。例如写入 `logs/hyper.log` 时，若 `logs/` 目录尚未建立，`is_open()` 会直接返回 `false`。程序要么预先确保目录存在，要么在打开前使用 `std::filesystem::create_directories` 建立目录。

此外，文件打开失败**默认不会抛出异常**。`std::ifstream` 只会在内部置位 `failbit`。如果忘记检查 `if (!fin.is_open())`，后续读写会静默失败，程序拿着未初始化的缓冲区继续往下执行，问题会被拖到很后面才暴露。

最后，处理非纯文本数据时，必须加上 `std::ios::binary`。在不带 `binary` 的文本模式下，部分平台会自动转换换行符（`\n` 与 `\r\n` 互转），甚至把特定控制字节当成文件结束标志，直接破坏图片、音频或可执行文件的字节结构。

## 二、分块读写与二进制复制：如何避免尾块截断与内存越界

搞清楚打开模式之后，下一个常见问题出现在文件复制环节。很多看似能跑通的代码，换一个大文件或二进制文件就会出错，典型失误有三类。

第一类是**关闭后继续读取**。写完源文件调用 `myfile.close()` 后，忘记重新以读模式打开就直接 `getline`，导致缓冲区里全是未初始化的栈内存。

第二类是**把数组名强转当长度**或**拿 `strlen` 算二进制长度**。写成 `dst.write(buf, size_t(buf) - 1)` 会把数组首地址强转成巨大整数传入，引发严重越界；而写成 `strlen(buf)` 在遇到二进制数据中合法的 `0x00` 字节时就会提前截断。

第三类是**直接用 `sizeof(buf)` 当写入长度**，或者**漏掉最后一块不满缓冲区的数据**。固定大小的缓冲区很难刚好整除文件总长度。当文件读到最后一块时，假设缓冲区为 1024 字节，文件只剩 300 字节，`src.read(buf, 1024)` 会读完这 300 字节并同时置位 `eofbit` 和 `failbit`。此时 `bool(src)` 变为 `false`，如果循环条件只写 `while (src.read(buf, sizeof(buf)))`，最后 300 字节就会直接丢失。

```sketch title="分块复制时最后一块的流状态与 gcount 机制" note="文件总长 2348 字节、缓冲区 1024 字节时的三次 read 过程。"
<svg viewBox="0 0 704 236">
  <rect class="panel" x="0" y="0" width="704" height="236" rx="12"/>
  <text class="caps" x="24" y="28">CHUNKED BINARY COPY (2348 BYTES / 1024B BUF)</text>

  <g class="node teal">
    <rect x="24" y="50" width="190" height="58" rx="6"/>
    <text class="b mid" x="119" y="70">第 1 次 read(1024)</text>
    <text class="small mid" x="119" y="92">gcount = 1024 · bool(src) = true</text>
  </g>
  <path class="edge" d="M214 79 H246" marker-end="url(#arrow)"/>

  <g class="node teal">
    <rect x="250" y="50" width="190" height="58" rx="6"/>
    <text class="b mid" x="345" y="70">第 2 次 read(1024)</text>
    <text class="small mid" x="345" y="92">gcount = 1024 · bool(src) = true</text>
  </g>
  <path class="edge" d="M440 79 H472" marker-end="url(#arrow)"/>

  <g class="node clay">
    <rect x="476" y="50" width="204" height="58" rx="6"/>
    <text class="b mid" x="578" y="70">第 3 次 read(1024)</text>
    <text class="small mid" x="578" y="92">gcount = 300 · bool(src) = false</text>
  </g>

  <rect class="window" x="24" y="132" width="656" height="80" rx="8"/>
  <g class="node plain">
    <rect x="40" y="150" width="290" height="44" rx="6"/>
    <text class="mono mid" x="185" y="172">while (src.read(buf, 1024))</text>
  </g>
  <text class="accent small" x="342" y="168">第 3 次循环直接退出</text>
  <text class="small" x="342" y="186">尾部 300 字节丢失</text>

  <g class="node blue">
    <rect x="476" y="150" width="188" height="44" rx="6"/>
    <text class="b mid" x="570" y="166">加 || src.gcount() > 0</text>
    <text class="small mid" x="570" y="184">按 gcount() 写出 300B</text>
  </g>
  <path class="edge hot" d="M578 108 V146" marker-end="url(#arrow)"/>
</svg>
<svg viewBox="0 0 340 330">
  <rect class="panel" x="0" y="0" width="340" height="330" rx="12"/>
  <text class="caps" x="16" y="26">CHUNKED BINARY COPY (2348B)</text>

  <g class="node teal">
    <rect x="16" y="42" width="308" height="46" rx="6"/>
    <text class="b mid" x="170" y="58">第 1 / 2 次 read(1024)</text>
    <text class="small mid" x="170" y="76">每次 gcount = 1024 · bool(src) = true</text>
  </g>
  <path class="edge" d="M170 88 V110" marker-end="url(#arrow)"/>

  <g class="node clay">
    <rect x="16" y="114" width="308" height="48" rx="6"/>
    <text class="b mid" x="170" y="131">第 3 次 read(1024)：不足满块</text>
    <text class="small mid" x="170" y="149">gcount = 300 · eofbit+failbit 置位</text>
  </g>
  <path class="edge hot" d="M170 162 V184" marker-end="url(#arrow)"/>

  <g class="node plain">
    <rect x="16" y="188" width="308" height="52" rx="6"/>
    <text class="small mid" x="170" y="206">仅判 src.read(...)：第 3 块被跳过</text>
    <text class="accent small mid" x="170" y="226">结果：目标文件少 300 字节</text>
  </g>
  <path class="edge" d="M170 240 V260" marker-end="url(#arrow)"/>

  <g class="node blue">
    <rect x="16" y="264" width="308" height="50" rx="6"/>
    <text class="b mid" x="170" y="281">改为 src.read(...) || src.gcount() > 0</text>
    <text class="small mid" x="170" y="299">write(buf, src.gcount()) 精准写出 300B</text>
  </g>
</svg>
```

理解了这张状态流转图，通用的文件复制代码只需寥寥几行。只要以 `std::ios::binary` 打开并按原始字节搬运，文本文件和二进制文件可以用完全同一套实现：

```cpp
bool copyFile(const std::string& srcPath, const std::string& dstPath) {
    std::ifstream src(srcPath, std::ios::binary);
    std::ofstream dst(dstPath, std::ios::binary);
    if (!src.is_open() || !dst.is_open()) {
        return false;
    }

    char buf[4096];
    while (src.read(buf, sizeof(buf)) || src.gcount() > 0) {
        dst.write(buf, src.gcount());
    }
    return dst.good();
}
```

如果在更底层的 Linux POSIX 系统调用层面（`<fcntl.h>`、`<unistd.h>`），逻辑也是完全镜像的：`open` 打开源和目标文件描述符，循环调用 `n = read(src, buf, sizeof(buf))`，只要 `n > 0` 就调用 `write(dst, buf, n)`，最后 `close`。区别在于 POSIX `read()` 直接把实际字节数作为返回值，而 C++ `ifstream::read()` 返回流引用，需要通过 `gcount()` 单独取回实际字节数。

如果不需要控制分块大小或进度回调，C++ 标准库还提供两种更简洁的等价方案：

- 流缓冲区直传：`dst << src.rdbuf();`（同样要求双方以 `std::ios::binary` 打开）。
- C++17 文件系统接口：`std::filesystem::copy_file(srcPath, dstPath, std::filesystem::copy_options::overwrite_existing);`。

在 Linux 上验证二进制复制是否逐字节一致，直接运行 `cmp src_file dst_file` 即可；无输出且退出码为 0 表示两者完全一致。

## 三、逐行配置解析：行号对齐、空白裁剪与分层容错

说完原始字节的整块搬运，接下来看面向文本行的结构化解析。以常见的键值对配置加载器 `ConfigLoader` 为例，假设需要解析 `conf/server.conf`：

```ini
# 服务器配置
port = 9090
maxConn = 128
logPath = logs/hyper.log
logLevel = 2
timeout = 30
port 9090
```

这类解析器真正考验细节的地方，不在读取本身，而在四条边界规则：

- **行号必须在过滤前递增**：`++lineNo` 要放在 `while (std::getline(fin, line))` 的第一行。如果先跳过注释行和空行再计数，第 6 行的未知键和第 7 行的格式错误都会报出错误行号，排查配置时极易误导。
- **空白裁剪要同时覆盖空格、制表符和回车**：C++ `<string>` 没有内置 `trim`，需要借助 `find_first_not_of(" \t\r")` 和 `find_last_not_of(" \t\r")` 自行封装。尤其不能漏掉字符串字面量最前面的空格 `' '`；若误写成 `"\t\r"`，`port = 9090` 拆出的键会保留尾部空格变成 `"port "`，导致所有配置项都无法命中。
- **判空与判注释必须利用短路求值**：先 `line = trim(line)`，再写 `if (line.empty() || line[0] == '#') continue;`。`line.empty()` 必须放在左侧，保证空行不会越界访问 `line[0]`。
- **容错要分级**：遇到未知配置项（如 `timeout`）属于向前兼容场景，打印警告并继续解析；遇到缺少 `=` 的非法语法行（如 `port 9090`）属于配置损坏，立即设置 `errMsg` 并 `return false` 终止。

```sketch title="ConfigLoader 单行解析与分层容错流转" note="行号计数位于所有分支之前，未知键与格式错分别走警告和中断两条出口。"
<svg viewBox="0 0 704 206">
  <rect class="panel" x="0" y="0" width="704" height="206" rx="12"/>
  <text class="caps" x="24" y="28">LINE PARSING PIPELINE</text>

  <g class="node blue">
    <rect x="24" y="54" width="114" height="44" rx="6"/>
    <text class="b mid" x="81" y="70">getline(line)</text>
    <text class="small mid" x="81" y="87">++lineNo</text>
  </g>
  <path class="edge" d="M138 76 H162" marker-end="url(#arrow)"/>

  <g class="node plain">
    <rect x="166" y="54" width="126" height="44" rx="6"/>
    <text class="b mid" x="229" y="70">trim + 过滤</text>
    <text class="small mid" x="229" y="87">空行 / '#' 跳过</text>
  </g>
  <path class="edge" d="M292 76 H316" marker-end="url(#arrow)"/>

  <g class="node orange">
    <rect x="320" y="54" width="116" height="44" rx="6"/>
    <text class="b mid" x="378" y="70">find('=')</text>
    <text class="small mid" x="378" y="87">拆 key 与 val</text>
  </g>
  <path class="edge" d="M436 76 H464" marker-end="url(#arrow)"/>

  <g class="node teal">
    <rect x="468" y="54" width="212" height="44" rx="6"/>
    <text class="b mid" x="574" y="70">匹配已知字段并转换赋值</text>
    <text class="small mid" x="574" y="87">port / maxConn / logPath / logLevel</text>
  </g>

  <path class="edge hot" d="M378 98 V142" marker-end="url(#arrow)"/>
  <g class="node clay">
    <rect x="276" y="146" width="204" height="42" rx="6"/>
    <text class="b mid" x="378" y="162">未找到 '='：格式错误</text>
    <text class="small mid" x="378" y="179">填 errMsg 并立即 return false</text>
  </g>

  <path class="edge dash" d="M574 98 V142" marker-end="url(#arrow)"/>
  <g class="node violet">
    <rect x="500" y="146" width="180" height="42" rx="6"/>
    <text class="b mid" x="590" y="162">未知 key：仅警告</text>
    <text class="small mid" x="590" y="179">打印行号，继续下一行</text>
  </g>
</svg>
<svg viewBox="0 0 340 374">
  <rect class="panel" x="0" y="0" width="340" height="374" rx="12"/>
  <text class="caps" x="16" y="26">LINE PARSING PIPELINE</text>

  <g class="node blue">
    <rect x="16" y="42" width="308" height="44" rx="6"/>
    <text class="b mid" x="170" y="58">1. getline(fin, line) 并 ++lineNo</text>
    <text class="small mid" x="170" y="75">注释行与空行同样计入行号</text>
  </g>
  <path class="edge" d="M170 86 V106" marker-end="url(#arrow)"/>

  <g class="node plain">
    <rect x="16" y="110" width="308" height="44" rx="6"/>
    <text class="b mid" x="170" y="126">2. trim(" \t\r") 并过滤空行与 '#'</text>
    <text class="small mid" x="170" y="143">line.empty() || line[0] == '#'</text>
  </g>
  <path class="edge" d="M170 154 V174" marker-end="url(#arrow)"/>

  <g class="node orange">
    <rect x="16" y="178" width="308" height="44" rx="6"/>
    <text class="b mid" x="170" y="194">3. 查找 '=' 并切分 key / val</text>
    <text class="small mid" x="170" y="211">找不到立即设 errMsg 并 return false</text>
  </g>
  <path class="edge" d="M170 222 V242" marker-end="url(#arrow)"/>

  <g class="node teal">
    <rect x="16" y="246" width="308" height="44" rx="6"/>
    <text class="b mid" x="170" y="262">4. 匹配已知键并做类型转换</text>
    <text class="small mid" x="170" y="279">port / maxConn / logPath / logLevel</text>
  </g>
  <path class="edge dash" d="M170 290 V310" marker-end="url(#arrow)"/>

  <g class="node violet">
    <rect x="16" y="314" width="308" height="44" rx="6"/>
    <text class="b mid" x="170" y="330">5. 未知键分支：打印行号警告</text>
    <text class="small mid" x="170" y="347">不中断解析，继续读下一行</text>
  </g>
</svg>
```

此外要注意成员函数的 `static` 约束：`load()` 声明为静态成员函数时没有 `this` 指针，因此私有辅助函数 `trim()` 也必须声明为 `static`，否则无法在 `load()` 内直接调用。

```cpp
class ConfigLoader {
public:
    static bool load(const std::string& path, ServerConfig& out, std::string& errMsg) {
        std::ifstream fin(path);
        if (!fin.is_open()) {
            errMsg = "无法打开文件：" + path;
            return false;
        }
        std::string line;
        int lineNo = 0;
        while (std::getline(fin, line)) {
            ++lineNo;
            line = trim(line);
            if (line.empty() || line[0] == '#') continue;

            std::size_t pos = line.find('=');
            if (pos == std::string::npos) {
                errMsg = "第 " + std::to_string(lineNo) + " 行：格式错误，应为 key = value";
                return false;
            }
            std::string key = trim(line.substr(0, pos));
            std::string val = trim(line.substr(pos + 1));

            if (key == "port")          out.port = static_cast<uint16_t>(std::stoi(val));
            else if (key == "maxConn")  out.maxConn = std::stoi(val);
            else if (key == "logPath")  out.logPath = val;
            else if (key == "logLevel") out.logLevel = std::stoi(val);
            else std::cout << "[警告] 第 " << lineNo << " 行：未知配置项 " << key << "\n";
        }
        return true;
    }

private:
    static std::string trim(const std::string& s) {
        const char* ws = " \t\r";
        auto start = s.find_first_not_of(ws);
        if (start == std::string::npos) return "";
        auto end = s.find_last_not_of(ws);
        return s.substr(start, end - start + 1);
    }
};
```

## 四、追加日志与文件统计：`ios::app` 语义与 `seekg`/`tellg` 指针回拨

解决了读配置，服务进程接下来的两个常见需求是**持续追加日志**和**统计文件指标**。这两处分别对应文件流最容易写反的两个细节。

### 1. 追加写日志（`FileLogger`）与 C++ 字符串拼接陷阱

写日志文件绝对不能使用 `std::ofstream` 默认的截断模式，否则每次重启服务都会清空旧日志。必须显式传入 `std::ios::out | std::ios::app`，让操作系统把每次写入都固定追加到文件末尾。

编写 `log()` 时，还有一个非常高频的 C++ 语法坑。有其他语言经验的开发者容易写出下面这行代码：

```cpp
// 编译错误：const char* + int 是指针偏移，随后指针加指针非法
m_out << "[时间][" + level + "] " + msg + "\n";
```

在 C++ 中，字符串字面量 `"[时间]["` 的类型是 `const char*`，而不是 `std::string`。`const char* + int` 会执行指针算术偏移，再拿偏移后的 `const char*` 去加 `"] "`（另一个 `const char*`），编译器会直接报错。正确的习惯是完全使用流操作符 `<<` 分段输出，并配合 `levelToStr(level)` 与 `<ctime>` 格式化时间：

```cpp
void log(int level, const std::string& msg) {
    if (!(m_out.is_open() && m_out.good())) {
        std::cout << "[日志] 写入失败\n";
        return;
    }
    m_out << "[" << nowStr() << "][" << levelToStr(level) << "] " << msg << "\n";
    ++m_lines;
}
```

关闭日志时同样要检查正向条件 `if (m_out.is_open())`，切忌手滑多写一个 `!` 变成“未打开才关闭”。在类的析构函数 `~FileLogger()` 里顺手调用一次 `close()`，还可以利用 RAII 保证函数提前返回时日志流仍能安全刷新关闭。

### 2. 统计文件大小与行数（`statFile`）：单一读指针的回拨

用 `ifstream` 同时统计文件总字节数、总行数和最长行时，标准写法是先用 `seekg(0, std::ios::end)` 跳到文件末尾，用 `tellg()` 读取当前偏移量作为总字节数，再用 `getline` 逐行遍历。

这里最容易遗漏的步骤，就是 **`tellg()` 之后把读指针拨回开头**。因为 `ifstream` 内部只维护一个读指针 `g`（get pointer），如果跳过 `seekg(0, std::ios::beg)`，随后的 `getline` 会直接从文件末尾开始读，第一时间遇到 EOF，统计出来的行数必然是 0。

```sketch title="statFile 中读指针（get pointer）的三步位置变化" note="缺少第 2 步回拨时，getline 会直接从 EOF 起步导致行数为 0。"
<svg viewBox="0 0 704 196">
  <rect class="panel" x="0" y="0" width="704" height="196" rx="12"/>
  <text class="caps" x="24" y="28">GET POINTER POSITION IN STATFILE</text>

  <rect class="window" x="24" y="54" width="656" height="44" rx="6"/>
  <text class="mono" x="40" y="76">0 B</text>
  <text class="small mid" x="352" y="76">logs/hyper.log（连续两次运行共 6 行，368 字节）</text>
  <text class="mono end" x="664" y="76">368 B (EOF)</text>

  <g class="node orange">
    <rect x="466" y="122" width="214" height="50" rx="6"/>
    <text class="b mid" x="573" y="139">1. seekg(0, ios::end)</text>
    <text class="small mid" x="573" y="157">tellg() 返回 368 字节</text>
  </g>
  <path class="edge" d="M620 98 V118" marker-end="url(#arrow)"/>

  <g class="node blue">
    <rect x="24" y="122" width="210" height="50" rx="6"/>
    <text class="b mid" x="129" y="139">2. seekg(0, ios::beg)</text>
    <text class="small mid" x="129" y="157">回拨至 0 偏移（缺此步读出 0 行）</text>
  </g>
  <path class="edge hot" d="M466 147 H238" marker-end="url(#arrow)"/>

  <g class="node teal">
    <rect x="252" y="122" width="196" height="50" rx="6"/>
    <text class="b mid" x="350" y="139">3. while (getline)</text>
    <text class="small mid" x="350" y="157">逐行计数并记录最长行</text>
  </g>
  <path class="edge" d="M129 122 V102" marker-end="url(#arrow)"/>
</svg>
<svg viewBox="0 0 340 286">
  <rect class="panel" x="0" y="0" width="340" height="286" rx="12"/>
  <text class="caps" x="16" y="26">GET POINTER IN STATFILE</text>

  <g class="node orange">
    <rect x="16" y="42" width="308" height="50" rx="6"/>
    <text class="b mid" x="170" y="59">1. seekg(0, ios::end) + tellg()</text>
    <text class="small mid" x="170" y="77">读指针跳到文件尾，取得总字节数</text>
  </g>
  <path class="edge hot" d="M170 92 V118" marker-end="url(#arrow)"/>

  <g class="node blue">
    <rect x="16" y="122" width="308" height="56" rx="6"/>
    <text class="b mid" x="170" y="140">2. seekg(0, ios::beg) 回拨开头</text>
    <text class="small mid" x="170" y="160">必须回拨，否则后续 getline 读出 0 行</text>
  </g>
  <path class="edge" d="M170 178 V204" marker-end="url(#arrow)"/>

  <g class="node teal">
    <rect x="16" y="208" width="308" height="56" rx="6"/>
    <text class="b mid" x="170" y="226">3. while (getline(fin, line))</text>
    <text class="small mid" x="170" y="246">累计行数，比较 line.size() 更新最长行</text>
  </g>
</svg>
```

对应实现短小而清晰，并用 `std::ios::binary` 打开以保证 `tellg()` 统计的字节数与 `wc -c`、`ls -l` 严格对齐：

```cpp
FileStat statFile(const std::string& path) {
    FileStat st;
    std::ifstream fin(path, std::ios::binary);
    if (!fin.is_open()) {
        return st;
    }
    fin.seekg(0, std::ios::end);
    st.bytes = fin.tellg();
    fin.seekg(0, std::ios::beg);

    std::string line;
    while (std::getline(fin, line)) {
        ++st.lines;
        if (line.size() > st.longestLine.size()) {
            st.longestLine = line;
            st.longestLineNo = st.lines;
        }
    }
    return st;
}
```

## 五、文件流高频踩坑与面试自查清单

回到开头的四类故障，把文件流日常排错与面试高频追问收拢成一张对照表，写完代码后逐条对照即可避开绝大多数低级失误。

```data title="C++ 文件流高频误用与标准修法对照" note="按工程出现频率整理。"
故障现象 | 常见错误写法 | 根因与标准修法
目标文件无法创建 | fstream f("a.txt") | fstream 默认 in\|out 不建文件；改用 ofstream 或显式加 ios::out\|ios::trunc
二进制复制截断或乱码 | 用 getline / strlen 或漏加 binary | 二进制含 0x00 与换行；必须 ios::binary + read/write
文件尾块丢失或夹杂垃圾 | 仅判 read() 或按 sizeof(buf) 写 | 改用 read(...) \|\| gcount() > 0，且严格写 gcount() 字节
重启后历史日志消失 | ofstream("a.log") 默认打开 | 默认隐含 trunc；日志必须传 ios::out \| ios::app
tellg 后逐行读出 0 行 | 测完字节数未调用 seekg 回开头 | 读指针停在 EOF；必须 seekg(0, ios::beg) 复位
行号偏移与键匹配失败 | 过滤注释后再 ++lineNo，trim 漏空格 | 先 ++lineNo 再过滤；ws 必须含空格 " \t\r"
日志拼接编译失败 | "[time]" + level + msg | const char* + int 是指针偏移；改用流操作符 << 分段写入
```

把“打开模式、实际字节数、读指针位置”这三项状态放在脑子里，再回头看文件复制、配置解析、追加日志和文件统计，它们不再是四个彼此孤立的 API 片段，而是同一套有状态流模型的自然展开。
