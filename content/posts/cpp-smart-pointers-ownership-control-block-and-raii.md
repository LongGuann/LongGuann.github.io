---
title: "C++ 智能指针深解：从 auto_ptr 缺陷到 unique_ptr、控制块与循环引用破局"
description: "从 auto_ptr 被标准移除的根因切入，结合 SessionPool、RecvBuffer、Room/Session 循环引用实测与服务器启动闭环，系统拆解 unique_ptr、shared_ptr 双指针控制块、线程安全边界与 weak_ptr::lock 机制。"
date: 2026-12-14
tag: "C++"
tags:
  - "C++"
  - "智能指针"
  - "RAII"
  - "内存管理"
---

智能指针的基本原理并不复杂：在栈上放一个包装对象，重载 `*` 和 `->` 运算符，离开作用域时由析构函数自动释放底层堆指针。但同样是这套 RAII 封装，历史上的 `std::auto_ptr` 却在一次普通赋值后就能引发空指针段错误，最终在 C++17 被彻底删除；而引入引用计数的 `std::shared_ptr`，一旦两个对象互相持有，又会出现析构次数为 0 的内存泄漏。

这两个反差指向同一个底层事实：**自动释放只是表面手段，智能指针真正建模的是对象的所有权语义**。独占、共享和弱观察三种关系如果不靠类型系统清晰划分，错误就会被推迟到运行期，轻则泄漏内存，重则重复释放或崩溃。

下文按五步完整展开现代 C++ 智能指针的设计逻辑：

1. **RAII 基线与 `auto_ptr` 的历史教训**：明确栈对象管理堆资源的机制，剖析“拷贝语法暗做移动”为何必然失效。
2. **`unique_ptr` 与零开销独占所有权**：结合固定槽位会话池 `SessionPool` 与动态数组缓冲区 `RecvBuffer`，拆解 `std::move`、`get()` 借用与 `unique_ptr<T[]>`。
3. **`shared_ptr` 双指针控制块与线程安全边界**：画清对象指针与控制块内存模型，厘清 `make_shared` 的性能与延迟释放权衡，以及引用计数原子性的真实边界。
4. **`weak_ptr` 破局循环引用**：通过 `Room` 与 `Session` 的 `use_count()` 实测对比，解释为什么从属方必须持弱引用，以及并发下必须使用 `lock()` 而非 `expired()`。
5. **实战选型、五大误用与零裸 `new/delete` 闭环**：收拢选型决策表、高频踩坑清单与 RAII 逆序析构的工程设计。

## 一、RAII 基线与 `auto_ptr` 的历史教训

传统裸指针管理堆内存有四个常见隐患：忘记 `delete` 或异常提前返回引发内存泄漏、多处释放引发双重释放（Double Free）、释放后残留悬空指针，以及接口上看不出“谁负责释放”的所有权归属。

RAII（Resource Acquisition Is Initialization，资源获取即初始化）把堆资源绑定到栈对象的生命周期上。构造函数接管资源，析构函数释放资源。只要栈对象离开作用域，即便中途触发异常栈展开，编译器也保证调用其析构函数。

C++98 推出的 `std::auto_ptr` 已经具备了这套封装壳子，但它错在所有权转移的语法设计上。看下面这段代码：

```cpp
std::auto_ptr<Person> p1(new Person());
std::auto_ptr<Person> p2 = p1; // 表面是拷贝，底层已把 p1 置为 nullptr
p1->setAge(10);                // 编译通过，运行期解引用空指针直接崩溃
```

执行 `p2 = p1` 后，`p1` 和 `p2` 并非共同指向同一个对象，而是 `p1` 内部的裸指针被悄悄掏空为 `nullptr`。更糟糕的是，一旦把 `auto_ptr` 按值传给函数，或者放进需要内部拷贝元素的 `std::vector`，调用方持有的原指针会在毫无察觉的情况下失效。

```sketch title="auto_ptr 与 unique_ptr 在所有权转移上的设计分水岭" note="核心区别在于把隐患留在运行期崩溃，还是提前到编译期拦截。"
<svg viewBox="0 0 704 204">
  <rect class="panel" x="0" y="0" width="340" height="204" rx="12"/>
  <text class="caps" x="20" y="28">AUTO_PTR (REMOVED IN C++17)</text>
  <g class="node plain">
    <rect x="20" y="48" width="300" height="40" rx="6"/>
    <text class="mono mid" x="170" y="68">auto_ptr p2 = p1;</text>
  </g>
  <path class="edge hot" d="M170 88 V114" marker-end="url(#arrow)"/>
  <g class="node clay">
    <rect x="20" y="118" width="300" height="66" rx="6"/>
    <text class="b mid" x="170" y="138">编译通过，p1 被暗中置空</text>
    <text class="small mid" x="170" y="158">后续误用 p1->... 运行期段错误</text>
    <text class="small mid" x="170" y="174">无法安全放入 STL 容器</text>
  </g>

  <rect class="panel" x="364" y="0" width="340" height="204" rx="12"/>
  <text class="caps" x="384" y="28">UNIQUE_PTR (C++11+ STANDARD)</text>
  <g class="node blue">
    <rect x="384" y="48" width="300" height="40" rx="6"/>
    <text class="mono mid" x="534" y="68">unique_ptr p2 = std::move(p1);</text>
  </g>
  <path class="edge" d="M534 88 V114" marker-end="url(#arrow)"/>
  <g class="node teal">
    <rect x="384" y="118" width="300" height="66" rx="6"/>
    <text class="b mid" x="534" y="138">禁用拷贝，写 p2 = p1 编译期报错</text>
    <text class="small mid" x="534" y="158">必须显式 std::move，语义清晰</text>
    <text class="small mid" x="534" y="174">原生支持容器与动态数组 delete[]</text>
  </g>
</svg>
<svg viewBox="0 0 340 318">
  <rect class="panel" x="0" y="0" width="340" height="148" rx="12"/>
  <text class="caps" x="16" y="26">AUTO_PTR (C++17 已移除)</text>
  <g class="node plain">
    <rect x="16" y="40" width="308" height="36" rx="6"/>
    <text class="mono mid" x="170" y="58">auto_ptr p2 = p1;</text>
  </g>
  <path class="edge hot" d="M170 76 V94" marker-end="url(#arrow)"/>
  <g class="node clay">
    <rect x="16" y="98" width="308" height="38" rx="6"/>
    <text class="small mid" x="170" y="117">编译放行但掏空 p1 · 运行期崩溃</text>
  </g>

  <rect class="panel" x="0" y="166" width="340" height="152" rx="12"/>
  <text class="caps" x="16" y="192">UNIQUE_PTR (现代标准)</text>
  <g class="node blue">
    <rect x="16" y="206" width="308" height="36" rx="6"/>
    <text class="mono mid" x="170" y="224">unique_ptr p2 = std::move(p1);</text>
  </g>
  <path class="edge" d="M170 242 V260" marker-end="url(#arrow)"/>
  <g class="node teal">
    <rect x="16" y="264" width="308" height="40" rx="6"/>
    <text class="small mid" x="170" y="284">拷贝在编译期拦截 · 移动意图显式可见</text>
  </g>
</svg>
```

因此，C++11 正式将 `auto_ptr` 标记为废弃，并在 C++17 中将其彻底移除，由 `std::unique_ptr` 接替独占所有权职责。

## 二、`unique_ptr` 与零开销独占所有权

`std::unique_ptr` 应当作为日常开发约八成堆资源场景的默认选项。使用默认删除器时，`sizeof(std::unique_ptr<T>)` 严格等于 `sizeof(T*)`，不存在任何引用计数和额外堆分配开销。

### 1. 显式移动与借用边界：以 `SessionPool` 为例

在一个定长槽位的会话池 `SessionPool` 中，内部使用 `std::unique_ptr<Session> m_slots[8]` 管理全部连接对象。这组接口恰好集中体现了 `unique_ptr` 的三个核心动作：

- **创建用 `std::make_unique`**：插入新会话时写 `m_slots[m_count] = std::make_unique<Session>(fd, peer)`，消除裸 `new`，并保证异常安全。
- **删除前移必须 `std::move`**：移除中间某个槽位（例如 `fd=4`）时，后续元素前移必须写 `m_slots[j] = std::move(m_slots[j + 1])`。移动赋值发生瞬间，被覆盖槽位原先持有的 `Session` 立即自动析构；如果误写成直接赋值，编译器会因拷贝赋值函数被 `= delete` 而当场拦下。
- **查找返回 `.get()` 裸指针**：`find(int fd)` 只提供临时访问，不能转移所有权，因此返回 `m_slots[i].get()`。调用方只读使用该裸指针，绝不执行 `delete`，也不把它再交给其他智能指针。

```sketch title="SessionPool 删除中间槽位时的 std::move 前移与自动析构" note="移动赋值覆盖 m_slots[1] 时，旧对象 fd=4 立即触发 ~Session() 释放。"
<svg viewBox="0 0 704 206">
  <rect class="panel" x="0" y="0" width="704" height="206" rx="12"/>
  <text class="caps" x="24" y="28">SESSIONPOOL::REMOVE(FD=4)</text>

  <text class="small" x="24" y="72">删除前</text>
  <g class="node teal"><rect x="86" y="48" width="128" height="40" rx="6"/><text class="mid" x="150" y="68">slot[0] fd=3</text></g>
  <g class="node clay"><rect x="230" y="48" width="128" height="40" rx="6"/><text class="mid" x="294" y="68">slot[1] fd=4</text></g>
  <g class="node blue"><rect x="374" y="48" width="128" height="40" rx="6"/><text class="mid" x="438" y="68">slot[2] fd=5</text></g>
  <g class="node plain"><rect x="518" y="48" width="128" height="40" rx="6"/><text class="mute mid" x="582" y="68">slot[3] nullptr</text></g>

  <path class="edge hot" d="M438 88 V108 H294 V126" marker-end="url(#arrow)"/>
  <text class="accent small" x="454" y="112">std::move 前移：fd=4 自动析构</text>

  <text class="small" x="24" y="156">删除后</text>
  <g class="node teal"><rect x="86" y="132" width="128" height="40" rx="6"/><text class="mid" x="150" y="152">slot[0] fd=3</text></g>
  <g class="node blue"><rect x="230" y="132" width="128" height="40" rx="6"/><text class="mid" x="294" y="152">slot[1] fd=5</text></g>
  <g class="node plain"><rect x="374" y="132" width="128" height="40" rx="6"/><text class="mute mid" x="438" y="152">slot[2] nullptr</text></g>
  <g class="node plain"><rect x="518" y="132" width="128" height="40" rx="6"/><text class="mute mid" x="582" y="152">slot[3] nullptr</text></g>
</svg>
<svg viewBox="0 0 340 248">
  <rect class="panel" x="0" y="0" width="340" height="248" rx="12"/>
  <text class="caps" x="16" y="26">SESSIONPOOL::REMOVE(FD=4)</text>

  <text class="small" x="16" y="50">删除前（m_count = 3）</text>
  <g class="node teal"><rect x="16" y="60" width="96" height="36" rx="5"/><text class="small mid" x="64" y="78">[0] fd=3</text></g>
  <g class="node clay"><rect x="122" y="60" width="96" height="36" rx="5"/><text class="small mid" x="170" y="78">[1] fd=4</text></g>
  <g class="node blue"><rect x="228" y="60" width="96" height="36" rx="5"/><text class="small mid" x="276" y="78">[2] fd=5</text></g>

  <path class="edge hot" d="M276 96 V122 H170 V142" marker-end="url(#arrow)"/>
  <text class="accent small mid" x="170" y="134">std::move 覆盖 [1]，触发 ~Session(4)</text>

  <text class="small" x="16" y="168">删除后（m_count = 2）</text>
  <g class="node teal"><rect x="16" y="178" width="96" height="36" rx="5"/><text class="small mid" x="64" y="196">[0] fd=3</text></g>
  <g class="node blue"><rect x="122" y="178" width="96" height="36" rx="5"/><text class="small mid" x="170" y="196">[1] fd=5</text></g>
  <g class="node plain"><rect x="228" y="178" width="96" height="36" rx="5"/><text class="mute small mid" x="276" y="196">[2] null</text></g>
</svg>
```

### 2. 管理动态数组与自定义删除器：`RecvBuffer`

除了单个对象，`std::unique_ptr<char[]>` 针对数组类型做了偏特化：既支持下标访问 `m_buf[i]`，又在析构时通过 `std::default_delete<char[]>` 自动调用 `delete[]`，不会像普通指针那样误调单对象 `delete`。

在网络接收缓冲区 `RecvBuffer` 中，只需两步就能实现零裸 `new/delete` 的自动倍增扩容：

```cpp
class RecvBuffer {
public:
    explicit RecvBuffer(std::size_t capacity = 64)
        : m_buf(std::make_unique<char[]>(capacity)), m_cap(capacity), m_len(0) {}

    void ensure(std::size_t need) {
        if (need <= m_cap) return;
        std::size_t newCap = m_cap == 0 ? 64 : m_cap;
        while (newCap < need) newCap *= 2;

        auto newBuf = std::make_unique<char[]>(newCap);
        if (m_len > 0) std::memcpy(newBuf.get(), m_buf.get(), m_len);
        m_buf = std::move(newBuf); // 旧数组自动调用 delete[]
        m_cap = newCap;
    }

private:
    std::unique_ptr<char[]> m_buf;
    std::size_t m_cap = 0;
    std::size_t m_len = 0;
};
```

当接收数据依次触发 16 → 64 → 128 字节扩容时，每一次 `m_buf = std::move(newBuf)` 都会同步完成新缓冲区接管与旧数组 `delete[]` 回收。

更进一步，`unique_ptr` 还允许传入自定义删除器（例如管理 C 标准库的 `FILE*`），让任何需要成对获取和释放的系统资源都纳入 RAII 管辖。

## 三、`shared_ptr` 双指针控制块与线程安全边界

当一个对象需要被多个模块同时持有、且无法在编译期确定谁最后释放时，就需要引入基于引用计数的 `std::shared_ptr`。

### 1. 双指针与控制块内存模型

一个 `std::shared_ptr<T>` 对象本身通常占用 **2 个指针大小**（64 位平台为 16 字节）：

- **对象指针**：指向堆上的目标对象 `T`。
- **控制块指针**：指向堆上的控制块（Control Block），内部存放强引用计数（`use_count`）、弱引用计数（`weak_count`）以及删除器、分配器等元数据。

生命周期由两个计数严格拆分：

- **强引用计数归 0** 时，立即调用 `~T()` 销毁目标对象。
- **强引用计数与弱引用计数同时归 0** 时，才释放控制块本身占用的堆内存。

```sketch title="shared_ptr 两种构造方式在堆内存布局上的差异" note="make_shared 把对象与控制块合并为单次堆分配，但整块内存需待 weak_count 归零后一并归还。"
<svg viewBox="0 0 704 236">
  <rect class="panel" x="0" y="0" width="340" height="236" rx="12"/>
  <text class="caps" x="20" y="28">SHARED_PTR(NEW T) · 两次分配</text>
  <g class="node blue">
    <rect x="20" y="50" width="116" height="64" rx="6"/>
    <text class="b mid" x="78" y="68">shared_ptr</text>
    <text class="small mid" x="78" y="86">ptr → 对象</text>
    <text class="small mid" x="78" y="102">ctrl → 控制块</text>
  </g>
  <g class="node teal">
    <rect x="176" y="48" width="144" height="44" rx="6"/>
    <text class="b mid" x="248" y="64">堆块 1：对象 T</text>
    <text class="small mid" x="248" y="81">强计数归 0 即释放</text>
  </g>
  <g class="node violet">
    <rect x="176" y="114" width="144" height="58" rx="6"/>
    <text class="b mid" x="248" y="132">堆块 2：控制块</text>
    <text class="small mid" x="248" y="149">strong / weak count</text>
    <text class="small mid" x="248" y="164">强弱均归 0 才释放</text>
  </g>
  <path class="edge" d="M136 72 H172" marker-end="url(#arrow)"/>
  <path class="edge" d="M136 98 H154 V143 H172" marker-end="url(#arrow)"/>
  <text class="small" x="20" y="204">优点：对象大时可先归还堆块 1</text>
  <text class="small" x="20" y="220">缺点：两次 new，局部性较差</text>

  <rect class="panel" x="364" y="0" width="340" height="236" rx="12"/>
  <text class="caps" x="384" y="28">MAKE_SHARED&lt;T&gt;() · 一次连续分配</text>
  <g class="node blue">
    <rect x="384" y="64" width="116" height="64" rx="6"/>
    <text class="b mid" x="442" y="82">shared_ptr</text>
    <text class="small mid" x="442" y="100">ptr → 对象</text>
    <text class="small mid" x="442" y="116">ctrl → 控制块</text>
  </g>
  <rect class="window" x="530" y="46" width="156" height="128" rx="8"/>
  <g class="node violet">
    <rect x="540" y="56" width="136" height="50" rx="5"/>
    <text class="b mid" x="608" y="73">控制块</text>
    <text class="small mid" x="608" y="91">strong / weak</text>
  </g>
  <g class="node teal">
    <rect x="540" y="112" width="136" height="52" rx="5"/>
    <text class="b mid" x="608" y="130">对象 T</text>
    <text class="small mid" x="608" y="148">相邻布局更友好</text>
  </g>
  <path class="edge" d="M500 84 H536" marker-end="url(#arrow)"/>
  <path class="edge" d="M500 112 H516 V138 H536" marker-end="url(#arrow)"/>
  <text class="small" x="384" y="204">优点：单次堆分配，默认首选</text>
  <text class="small" x="384" y="220">注意：weak 存活时整块内存延迟归还</text>
</svg>
<svg viewBox="0 0 340 326">
  <rect class="panel" x="0" y="0" width="340" height="154" rx="12"/>
  <text class="caps" x="16" y="26">SHARED_PTR(NEW T) · 两次堆分配</text>
  <g class="node teal">
    <rect x="16" y="42" width="144" height="48" rx="6"/>
    <text class="b mid" x="88" y="60">堆块 1：对象 T</text>
    <text class="small mid" x="88" y="78">强计数归 0 释放</text>
  </g>
  <g class="node violet">
    <rect x="180" y="42" width="144" height="48" rx="6"/>
    <text class="b mid" x="252" y="60">堆块 2：控制块</text>
    <text class="small mid" x="252" y="78">强弱归 0 释放</text>
  </g>
  <text class="small" x="16" y="114">对象大且存在长期 weak_ptr 时，</text>
  <text class="small" x="16" y="132">可先释放对象内存，仅留控制块。</text>

  <rect class="panel" x="0" y="170" width="340" height="156" rx="12"/>
  <text class="caps" x="16" y="196">MAKE_SHARED&lt;T&gt;() · 一次连续分配</text>
  <rect class="window" x="16" y="210" width="308" height="58" rx="6"/>
  <g class="node violet">
    <rect x="24" y="218" width="136" height="42" rx="5"/>
    <text class="b mid" x="92" y="239">控制块</text>
  </g>
  <g class="node teal">
    <rect x="170" y="218" width="146" height="42" rx="5"/>
    <text class="b mid" x="243" y="239">对象 T（紧邻）</text>
  </g>
  <text class="small" x="16" y="290">默认首选：少一次分配、缓存命中更高；</text>
  <text class="small" x="16" y="308">但整块内存需等全部 weak_ptr 析构才归还。</text>
</svg>
```

### 2. 线程安全边界：别把“引用计数原子”当成“对象线程安全”

面试与并发开发里，对 `shared_ptr` 线程安全性的误解非常普遍。需要把三个层面严格切分：

- **安全**：控制块内的强弱引用计数增减是原子操作。多个线程各自拷贝、析构**不同的** `shared_ptr` 实例（即便指向同一底层对象），不会发生计数竞争。
- **不安全（指针变量本身）**：多线程同时读写**同一个** `shared_ptr` 变量（例如线程 A 读取 `sp`，线程 B 调用 `sp.reset()`），存在数据竞争，必须加锁或使用 C++20 `std::atomic<std::shared_ptr<T>>`。
- **不安全（底层对象数据）**：多个线程通过各自的 `shared_ptr` 修改底层对象 `T` 的成员变量，仍需业务层自行加锁保护。

## 四、`weak_ptr` 破局循环引用与 `lock()` 机制

引用计数有一个天然盲区：有向环。一旦对象图里出现闭环，所有外部指针退出作用域后，环内节点的强引用计数仍停留在 1，永远无法归零。

以聊天室模型 `Room` 与 `Session` 为例：

- **双向强引用版本**：`Room` 持 `std::shared_ptr<Session>`，`Session` 也持 `std::shared_ptr<Room>`。作用域块结束前，实测 `room.use_count() == 2`、`session.use_count() == 2`。离开作用域后，局部指针销毁，二者计数各减 1，均滞留在 `1`，**析构次数为 0**，两个堆对象全部泄漏。
- **单向弱引用版本**：明确“房间拥有会话”的从属关系，将 `Session` 回指 `Room` 的成员改为 `std::weak_ptr<Room>`。作用域块结束前，实测 `room.use_count() == 1`、`session.use_count() == 2`。离开作用域时，`room` 强计数归 0 触发 `~Room()`，随即释放 `m_session`，`session` 强计数归 0 触发 `~Session()`，**析构次数为 2**，外部观察者读到 `room.use_count() == 0`。

```sketch title="Room 与 Session 的强引用环路与 weak_ptr 破局对比" note="实测结果：双向强引用离开块后析构 0 次；回指改 weak_ptr 后析构 2 次。"
<svg viewBox="0 0 704 220">
  <rect class="panel" x="0" y="0" width="340" height="220" rx="12"/>
  <text class="caps" x="20" y="28">双向 SHARED_PTR · 循环泄漏</text>

  <g class="node clay">
    <rect x="24" y="64" width="118" height="52" rx="6"/>
    <text class="b mid" x="83" y="83">Room</text>
    <text class="small mid" x="83" y="101">use_count: 2 → 1</text>
  </g>
  <g class="node clay">
    <rect x="198" y="64" width="118" height="52" rx="6"/>
    <text class="b mid" x="257" y="83">Session</text>
    <text class="small mid" x="257" y="101">use_count: 2 → 1</text>
  </g>
  <path class="edge hot" d="M142 78 H194" marker-end="url(#arrow)"/>
  <text class="small mid" x="170" y="70">shared</text>
  <path class="edge hot" d="M198 102 H146" marker-end="url(#arrow)"/>
  <text class="accent small mid" x="170" y="118">shared</text>

  <text class="accent b" x="24" y="164">离开作用域后：析构次数 = 0</text>
  <text class="small" x="24" y="186">二者互持强引用，强计数卡死在 1</text>

  <rect class="panel" x="364" y="0" width="340" height="220" rx="12"/>
  <text class="caps" x="384" y="28">单向 WEAK_PTR · 正常释放</text>

  <g class="node teal">
    <rect x="388" y="64" width="118" height="52" rx="6"/>
    <text class="b mid" x="447" y="83">Room</text>
    <text class="small mid" x="447" y="101">use_count: 1 → 0</text>
  </g>
  <g class="node blue">
    <rect x="562" y="64" width="118" height="52" rx="6"/>
    <text class="b mid" x="621" y="83">Session</text>
    <text class="small mid" x="621" y="101">use_count: 2 → 0</text>
  </g>
  <path class="edge" d="M506 78 H558" marker-end="url(#arrow)"/>
  <text class="small mid" x="534" y="70">shared</text>
  <path class="edge dash" d="M562 102 H510" marker-end="url(#arrow)"/>
  <text class="small mid" x="534" y="118">weak</text>

  <text class="b" x="388" y="164">离开作用域后：析构次数 = 2</text>
  <text class="small" x="388" y="186">~Room() 释放 m_session，连带触发 ~Session()</text>
</svg>
<svg viewBox="0 0 340 310">
  <rect class="panel" x="0" y="0" width="340" height="146" rx="12"/>
  <text class="caps" x="16" y="26">双向 SHARED_PTR · 析构 0 次</text>
  <g class="node clay"><rect x="16" y="42" width="112" height="44" rx="6"/><text class="b mid" x="72" y="58">Room</text><text class="small mid" x="72" y="75">计数 2 → 1</text></g>
  <g class="node clay"><rect x="212" y="42" width="112" height="44" rx="6"/><text class="b mid" x="268" y="58">Session</text><text class="small mid" x="268" y="75">计数 2 → 1</text></g>
  <path class="edge hot" d="M128 56 H208" marker-end="url(#arrow)"/>
  <path class="edge hot" d="M212 72 H132" marker-end="url(#arrow)"/>
  <text class="accent small mid" x="170" y="116">离开块后双方计数仍为 1，发生泄漏</text>

  <rect class="panel" x="0" y="162" width="340" height="148" rx="12"/>
  <text class="caps" x="16" y="188">单向 WEAK_PTR · 析构 2 次</text>
  <g class="node teal"><rect x="16" y="204" width="112" height="44" rx="6"/><text class="b mid" x="72" y="220">Room</text><text class="small mid" x="72" y="237">计数 1 → 0</text></g>
  <g class="node blue"><rect x="212" y="204" width="112" height="44" rx="6"/><text class="b mid" x="268" y="220">Session</text><text class="small mid" x="268" y="237">计数 2 → 0</text></g>
  <path class="edge" d="M128 218 H208" marker-end="url(#arrow)"/>
  <path class="edge dash" d="M212 234 H132" marker-end="url(#arrow)"/>
  <text class="small mid" x="170" y="278">弱引用不增计数，先 ~Room 再 ~Session</text>
</svg>
```

访问 `weak_ptr` 所观察的对象时，不能直接解引用，也不能写成“先判 `expired()` 再使用”。并发场景下，刚判断完 `expired()` 为 `false`，另一线程就可能销毁目标对象，形成经典竞态窗口。

正确方式是直接调用 **`lock()`**，它以原子方式检查存活并将强引用计数加 1，返回一个临时 `shared_ptr`：

```cpp
if (auto room = m_room.lock()) {
    // 只要 room 存活，强引用计数至少为 1，本作用域内对象不会被销毁
    std::cout << "所属房间：" << room->name << "\n";
}
```

## 五、实战选型、五大误用与零裸 `new/delete` 闭环

把前面三类指针放回真实服务端启动流程里，所有权边界就会变得非常清楚：

```data title="现代 C++ 指针与引用选型决策表" note="优先从上往下选择最轻量、语义最明确的类型。"
类型 | 所有权语义 | 额外开销 | 适用场景
T& / const T& / T* | 无（仅借用） | 0 | 函数参数传递（不参与生命周期管理）
std::unique_ptr<T> | 独占 | 1 个指针（零额外堆分配） | 默认首选：会话池槽位、工厂返回值、动态缓冲区
std::shared_ptr<T> | 共享 | 2 个指针 + 控制块 + 原子计数 | 多模块共享生命周期、异步回调保活对象
std::weak_ptr<T> | 无（弱观察） | 2 个指针（共享控制块） | 打破循环引用、缓存表、观察者回调目标
```

工程落地时，有五个高频误用需要重点防范：

1. **用同一个裸指针初始化多个 `shared_ptr`**：会各自创建独立控制块，析构时必然触发双重释放。共享已有对象只能从已有 `shared_ptr` 拷贝。
2. **在成员函数内直接返回 `std::shared_ptr<T>(this)`**：根因同上，会为 `this` 建第二个控制块。正确做法是公有继承 `std::enable_shared_from_this<T>`，并在对象已由 `shared_ptr` 管理的前提下调用 `shared_from_this()`。
3. **对 `.get()` 返回的裸指针执行 `delete` 或二次托管**：`get()` 只用于对接不涉及所有权的旧接口。
4. **函数传参无脑按值传 `std::shared_ptr<T>`**：如果函数只是读取对象、并不保存一份所有权，按值传 `shared_ptr` 既引入无谓的原子计数加减，又强迫调用方必须使用 `shared_ptr`。此时直接传 `const T&` 或 `T*` 即可。
5. **忽略栈对象的逆序析构顺序**：在一个完整的服务启动流程里，如果先声明 `FileLogger logger`，再声明 `SessionPool pool`，由于 C++ 栈对象按**声明的逆序**析构，程序退出时会先由 `pool` 自动释放全部 `unique_ptr<Session>`，最后再由 `logger` 关闭日志文件并输出累计写入行数。

整个服务从读取配置、打开日志、建立 `shared_ptr<Room>`、用 `unique_ptr<Session>` 管理会话池、用 `weak_ptr<Room>` 回指房间，到用 `unique_ptr<char[]>` 自动扩容缓冲区，全程不需要出现一处裸 `new` 或 `delete`。

回到开头的问题：无论是 `auto_ptr` 的暗中掏空，还是 `shared_ptr` 的循环泄漏，本质都不是析构函数没工作，而是所有权契约没有在类型层面说清。把独占交给 `unique_ptr`、共享交给 `shared_ptr`、回指交给 `weak_ptr`、借用留给引用和裸指针，资源生命周期自然就能在编译期和作用域边界内闭合。
