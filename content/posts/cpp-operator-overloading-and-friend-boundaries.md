---
title: "C++ 运算符重载与友元的边界：什么时候该开这扇后门"
description: "结合 Order、TcpAddress、Packet 与 Server/HealthChecker 练习，理清运算符重载的成员/非成员选择、const 双版本下标、友元单向授权方向与封装取舍。"
date: 2026-12-09
tag: "C++"
tags:
  - "C++"
  - "运算符重载"
  - "友元"
  - "封装"
---

刚开始写 C++ 运算符重载和友元时，经常会遇到几个让人犹豫的细节：

同样是合并或追加数据，`Order` 的 `operator+` 要返回一个新对象，而 `Packet` 的 `operator+=` 却返回 `*this` 的引用。同样是重载流输出 `operator<<`，`TcpAddress` 和 `Server` 在类里声明了 `friend`，而 `Packet` 却完全不需要 `friend`。

到了友元类练习里，另一个高频卡点是方向写反：玩家 `Player` 持有血量和金币，游戏场景 `GameScene` 负责拾取金币和扣血，到底该在场景里声明玩家为友元，还是在玩家里声明场景为友元？

把这些问题串起来看，背后的底层原则其实只有两条：**运算符重载必须服从直观的语义契约（是否修改左操作数、左操作数属于谁），而友元的本质是“为了不向全世界暴露私有字段，只给极少数协作者开一扇定向后门”。**

本文结合今天的 `Order`、`TcpAddress`、`Packet` 与 `Server` 练习，按以下五步依次厘清边界：

1. **成员运算符与返回语义**：区分 `==` / `<`、`+` 与 `+=` 在参数、`const` 修饰和返回值上的不同契约。
2. **下标 `[]` 的双版本重载**：说明为什么 `Packet` 要同时提供非 `const` 和 `const` 两个 `operator[]`。
3. **为什么 `operator<<` 不能是成员函数**：拆解左操作数绑定机制，并对比何时该加 `friend`、何时只需普通外部函数。
4. **友元函数与友元类的授权方向**：用“谁的隐私被访问，就在谁里写 `friend`”拆解 `Dish` 与 `Player`/`GameScene`。
5. **友元的四条铁律与封装取舍**：借 `Server` 与 `HealthChecker` 说明为什么宁可用友元也不滥加 getter，以及为什么友元不可继承。

## 一、成员运算符：按语义决定 `const` 与返回值

重载运算符并不是发明新语法，而是让自定义类型拥有和内置类型一致的使用直觉。写任何一个运算符之前，先回答两个问题：它会修改当前对象吗？它应该返回新值还是返回引用？

以今天的 `TcpAddress`、`Order` 和 `Packet` 为例，常见成员运算符的契约非常清晰：

```data title="常见成员运算符的参数与返回值契约" note="凡是不修改当前对象的比较或算术运算符，函数末尾必须加 const。"
运算符 | 是否修改自身 | 推荐返回类型 | 典型语义
== / != / < | 否（加 const） | bool | 比较状态，!= 直接复用 !(*this == other)
+ | 否（加 const） | 按值返回新对象 | 生成合并副本，不篡改左右操作数
+= | 是（不加 const） | T&（return *this） | 原地追加，支持链式调用
[]（普通版） | 允许外部修改 | Elem& | 读写指定位置元素
[]（只读版） | 否（加 const） | const Elem& | 供 const 对象只读访问
```

对照 `TcpAddress` 的比较逻辑，可以看到这套契约如何落地：

```cpp
bool operator==(const TcpAddress& other) const {
    return m_ip == other.m_ip && m_port == other.m_port;
}

bool operator!=(const TcpAddress& other) const {
    return !(*this == other);
}

bool operator<(const TcpAddress& other) const {
    if (m_ip != other.m_ip) return m_ip < other.m_ip;
    return m_port < other.m_port;
}
```

而在 `Order::operator+` 与 `Packet::operator+=` 的对比中，返回值差异尤其关键。写 `Order merged = o1 + o2;` 时，调用者默认 `o1` 和 `o2` 保持原样，所以 `operator+` 末尾必须加 `const`，先拷一份 `Order merged = *this;`，合并后按值返回（切忌返回局部变量的引用）。

相反，写 `p += "GET"; p += " /";` 时，调用者明确要求原地修改 `p`，所以 `operator+=` 直接向 `m_data` 追加并返回 `*this` 的引用 `Packet&`，避免多余拷贝，也能支持连续调用。

## 二、下标 `[]` 的双版本：同时照顾可写与 `const` 只读

定好基本算术和比较契约后，来看一个更细的场景：`Packet` 内部封装了报文字符串 `m_data`，我们既想用 `p[0] = 'g';` 改写普通报文的首字节，又想让 `const Packet cp = p;` 能读出 `char ch = cp[0];`，同时禁止 `cp[0] = 'x';`。

如果只写一个 `char& operator[](int index)`，普通对象可以读写，但 `const Packet cp` 调用 `cp[0]` 会直接编译失败，因为非 `const` 成员函数不能被常量对象调用。

如果只写一个 `const char& operator[](int index) const`，常量对象能读了，但普通对象 `p[0] = 'g';` 又改不动了。

因此，下标运算符在 C++ 里几乎总是成对出现，利用函数末尾有无 `const` 形成重载：

```cpp
char& operator[](int index) { return m_data[index]; }
const char& operator[](int index) const { return m_data[index]; }
```

编译器会根据调用对象本身是不是 `const`，自动选出对应的版本：普通 `p[0]` 拿到可读可写的 `char&`，常量 `cp[0]` 拿到只读的 `const char&`，一旦尝试给 `cp[0]` 赋值，编译阶段就会拦下来。

## 三、为什么 `operator<<` 不能是成员函数

前面讨论的 `==`、`+`、`+=`、`[]`，左操作数都是自定义类自己，所以写成成员函数顺理成章。到了流输出 `std::cout << server` 这里，情况立刻变了。

当编译器看到 `a << b` 时，如果把 `operator<<` 写成 `Server` 的成员函数，隐式参数 `this` 会强制占据左操作数的位置。这意味着调用形式只能写成反直觉的 `server << std::cout`。

而要让 `std::cout << server` 成立，左操作数必须是 `std::ostream&`。我们不可能去修改标准库里 `std::ostream` 的源码，唯一的正路就是把 `operator<<` 写成类外部的**非成员函数**。

```sketch title="operator<< 写成非成员函数，左操作数才能交给 std::ostream" note="成员函数会把左操作数固定为 *this；非成员函数可以把 std::ostream& 放在第一位。"
<svg viewBox="0 0 704 206">
  <rect class="panel" x="0" y="0" width="344" height="206" rx="12"/>
  <text class="caps" x="16" y="26">MEMBER FUNCTION</text>
  <g class="node plain"><rect x="16" y="48" width="124" height="34" rx="4"/><text class="mono mid" x="78" y="65">cout &lt;&lt; s</text></g>
  <path class="edge hot" d="M140 65 H174" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="178" y="42" width="150" height="46" rx="4"/><text class="small b mid" x="253" y="59">Server::operator&lt;&lt;</text><text class="small mid" x="253" y="77">左操作数固定为 *this</text></g>
  <text class="small accent" x="16" y="122">不匹配：左侧是 ostream，不是 Server</text>
  <text class="small mute" x="16" y="148">若硬写成员函数，只能写 s &lt;&lt; cout</text>
  <text class="small mute" x="16" y="174">无法满足链式输出 cout &lt;&lt; s &lt;&lt; "\n"</text>

  <rect class="panel" x="360" y="0" width="344" height="206" rx="12"/>
  <text class="caps" x="376" y="26">NON-MEMBER FUNCTION</text>
  <g class="node plain"><rect x="376" y="48" width="124" height="34" rx="4"/><text class="mono mid" x="438" y="65">cout &lt;&lt; s</text></g>
  <path class="edge" d="M500 65 H534" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="538" y="42" width="150" height="46" rx="4"/><text class="small b mid" x="613" y="59">operator&lt;&lt;(os, s)</text><text class="small mid" x="613" y="77">左 ostream，右 Server</text></g>
  <text class="small" x="376" y="122">参数顺序完全匹配，返回 std::ostream&amp;</text>
  <text class="small mute" x="376" y="148">有 public 接口（如 Packet::data）无需友元</text>
  <text class="small mute" x="376" y="174">需直读私有成员（如 Server）再声明 friend</text>
</svg>
<svg viewBox="0 0 340 428">
  <rect class="panel" x="0" y="0" width="340" height="206" rx="12"/>
  <text class="caps" x="16" y="26">MEMBER FUNCTION</text>
  <g class="node plain"><rect x="16" y="48" width="112" height="34" rx="4"/><text class="mono mid" x="72" y="65">cout &lt;&lt; s</text></g>
  <path class="edge hot" d="M128 65 H162" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="166" y="42" width="158" height="46" rx="4"/><text class="small b mid" x="245" y="59">Server::operator&lt;&lt;</text><text class="small mid" x="245" y="77">左操作数固定为 *this</text></g>
  <text class="small accent" x="16" y="122">不匹配：左侧是 ostream，不是 Server</text>
  <text class="small mute" x="16" y="148">若硬写成员函数，只能写 s &lt;&lt; cout</text>
  <text class="small mute" x="16" y="174">无法满足链式输出 cout &lt;&lt; s &lt;&lt; "\n"</text>

  <rect class="panel" x="0" y="222" width="340" height="206" rx="12"/>
  <text class="caps" x="16" y="248">NON-MEMBER FUNCTION</text>
  <g class="node plain"><rect x="16" y="270" width="112" height="34" rx="4"/><text class="mono mid" x="72" y="287">cout &lt;&lt; s</text></g>
  <path class="edge" d="M128 287 H162" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="166" y="264" width="158" height="46" rx="4"/><text class="small b mid" x="245" y="281">operator&lt;&lt;(os, s)</text><text class="small mid" x="245" y="299">左 ostream，右 Server</text></g>
  <text class="small" x="16" y="344">参数顺序完全匹配，返回 std::ostream&amp;</text>
  <text class="small mute" x="16" y="370">有 public 接口（如 Packet::data）无需友元</text>
  <text class="small mute" x="16" y="396">需直读私有成员（如 Server）再声明 friend</text>
</svg>
```

这里顺带能看清一个常被忽略的区分：**非成员函数不等于友元函数。**

在题目三的 `Packet` 里，类本身已经提供了 `const std::string& data() const`，所以 `operator<<(std::ostream& os, const Packet& p)` 直接调用 `p.data()` 即可，完全不需要在 `Packet` 里写 `friend`。只有在类不打算公开某些字段（如题目四的 `Server`）时，才需要把外部函数声明为 `friend`。

## 四、友元函数与友元类的授权方向

既然知道了友元是类给外部函数开的通行证，写代码时最容易踩的两个坑也就浮出来了：参数传错类型，以及友元类写反方向。

### 1. 友元函数必须接收对象，而不是零散数值

在菜品总价练习里，如果把友元函数写成 `Add_price(double p1, double p2)`，函数体里只是两个普通数字相加，根本没有碰到 `Dish` 对象的任何成员，加不加 `friend` 毫无区别。

正确的写法是把 `const Dish& d1, const Dish& d2` 传进去，让这个外部函数直接访问私有的 `d1.price` 和 `d2.price`：

```cpp
class Dish {
private:
    std::string name;
    double price;
public:
    Dish(std::string name, double price) : name(std::move(name)), price(price) {}
    friend double calcTotalPrice(const Dish& d1, const Dish& d2);
};

// 类外定义时：不写 friend，也不加 Dish::
double calcTotalPrice(const Dish& d1, const Dish& d2) {
    return d1.price + d2.price;
}
```

### 2. 友元类方向口诀：谁的隐私被访问，就在谁里写 `friend`

回到游戏开发的例子：玩家 `Player` 持有私有成员血量 `hp`、金币 `gold`、装备和坐标；游戏场景 `GameScene` 需要执行拾取金币、移动和怪物攻击。

如果把关系理解成“场景的友元是玩家”，写成在 `GameScene` 里声明 `friend class Player;`，方向就完全反了。这相当于场景把钥匙交给了玩家，但场景自己依然摸不到玩家的血量和金币。

正确的做法是在 `Player` 里写 `friend class GameScene;`——把自家钥匙交出去的，永远是握着私有数据的那一方。

```sketch title="友元授权是单向的：由私有数据的持有者发出声明" note="GameScene 需要修改 Player 的私有状态，因此必须由 Player 声明 friend class GameScene。"
<svg viewBox="0 0 704 196">
  <rect class="panel" x="0" y="0" width="344" height="196" rx="12"/>
  <text class="caps" x="16" y="26">WRONG DIRECTION</text>
  <g class="node plain"><rect x="16" y="54" width="124" height="62" rx="4"/><text class="b mid" x="78" y="76">GameScene</text><text class="small mid" x="78" y="98">friend class Player</text></g>
  <path class="edge hot" d="M140 85 H196" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="200" y="54" width="128" height="62" rx="4"/><text class="b mid" x="264" y="76">Player</text><text class="small mid" x="264" y="98">private: hp, gold</text></g>
  <text class="small accent" x="16" y="148">结果：GameScene 仍无法访问 player.hp</text>
  <text class="small mute" x="16" y="172">只有 Player 拿到了 GameScene 的权限</text>

  <rect class="panel" x="360" y="0" width="344" height="196" rx="12"/>
  <text class="caps" x="376" y="26">CORRECT DIRECTION</text>
  <g class="node blue"><rect x="376" y="54" width="124" height="62" rx="4"/><text class="b mid" x="438" y="76">GameScene</text><text class="small mid" x="438" y="98">pickGold / attack</text></g>
  <path class="edge" d="M500 85 H556" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="560" y="54" width="128" height="62" rx="4"/><text class="b mid" x="624" y="76">Player</text><text class="small mid" x="624" y="98">friend GameScene</text></g>
  <text class="small" x="376" y="148">结果：GameScene 可直接读写 player.hp</text>
  <text class="small mute" x="376" y="172">外部其他代码仍受 private 保护</text>
</svg>
<svg viewBox="0 0 340 408">
  <rect class="panel" x="0" y="0" width="340" height="196" rx="12"/>
  <text class="caps" x="16" y="26">WRONG DIRECTION</text>
  <g class="node plain"><rect x="16" y="54" width="124" height="62" rx="4"/><text class="b mid" x="78" y="76">GameScene</text><text class="small mid" x="78" y="98">friend class Player</text></g>
  <path class="edge hot" d="M140 85 H192" marker-end="url(#arrow)"/>
  <g class="node clay"><rect x="196" y="54" width="128" height="62" rx="4"/><text class="b mid" x="260" y="76">Player</text><text class="small mid" x="260" y="98">private: hp, gold</text></g>
  <text class="small accent" x="16" y="148">结果：GameScene 仍无法访问 player.hp</text>
  <text class="small mute" x="16" y="172">只有 Player 拿到了 GameScene 的权限</text>

  <rect class="panel" x="0" y="212" width="340" height="196" rx="12"/>
  <text class="caps" x="16" y="238">CORRECT DIRECTION</text>
  <g class="node blue"><rect x="16" y="266" width="124" height="62" rx="4"/><text class="b mid" x="78" y="288">GameScene</text><text class="small mid" x="78" y="310">pickGold / attack</text></g>
  <path class="edge" d="M140 297 H192" marker-end="url(#arrow)"/>
  <g class="node teal"><rect x="196" y="266" width="128" height="62" rx="4"/><text class="b mid" x="260" y="288">Player</text><text class="small mid" x="260" y="310">friend GameScene</text></g>
  <text class="small" x="16" y="360">结果：GameScene 可直接读写 player.hp</text>
  <text class="small mute" x="16" y="384">外部其他代码仍受 private 保护</text>
</svg>
```

此外，代码排布上建议先做前向声明 `class GameScene;`，再完整定义 `Player`，最后定义 `GameScene`。这样 `GameScene` 的成员函数体就能看到 `Player` 的完整字段，不用拆到类外再补定义。

## 五、友元的四条边界与封装取舍

既然友元能直接访问私有成员，一个很自然的问题是：它是不是破坏了面向对象的封装？在题目四里，为什么宁愿给 `Server` 加上 `friend class HealthChecker;`，也不愿顺手加两个 `public` getter？

把两者对比一下，反而会发现克制地使用友元是在**保护封装**：

- **加 `public` getter**：等于向整个代码库的所有调用者敞开大门，一旦有外部模块依赖了 `m_name` 或 `m_port` 的内部表示，日后重构 `Server` 就会牵一发而动全身。
- **加 `friend class HealthChecker`**：只向巡检组件这一处受信任的内部协作者开放读取权限，对其他所有外部代码依然维持 `private` 屏障，把耦合严格锁定在极小范围内。

为了防止这扇后门失控，C++ 在语言层面为友元立下了四条硬性边界：

```sketch title="友元的四条语言边界，把特权锁在最小范围" note="friend 声明写在 public/protected/private 哪个区块效果相同，但权限绝不会自动扩散。"
<svg viewBox="0 0 704 204">
  <rect class="panel" x="0" y="0" width="704" height="204" rx="12"/>
  <text class="caps" x="24" y="28">FOUR BOUNDARIES OF FRIEND</text>

  <g class="node blue">
    <rect x="24" y="44" width="320" height="64" rx="6"/>
    <text class="b" x="40" y="67">1. 单向性</text>
    <text class="small" x="40" y="90">A 声明 B 为友元，不代表 A 能访问 B 的私有成员</text>
  </g>
  <g class="node teal">
    <rect x="360" y="44" width="320" height="64" rx="6"/>
    <text class="b" x="376" y="67">2. 不可传递</text>
    <text class="small" x="376" y="90">A 的友元是 B，B 的友元是 C，C 不是 A 的友元</text>
  </g>
  <g class="node orange">
    <rect x="24" y="122" width="320" height="64" rx="6"/>
    <text class="b" x="40" y="145">3. 不可继承</text>
    <text class="small" x="40" y="168">基类的友元不能直接访问派生类新增的私有成员</text>
  </g>
  <g class="node violet">
    <rect x="360" y="122" width="320" height="64" rx="6"/>
    <text class="b" x="376" y="145">4. 不受区块限制</text>
    <text class="small" x="376" y="168">friend 写在 public 或 private 区域效果完全一致</text>
  </g>
</svg>
<svg viewBox="0 0 340 350">
  <rect class="panel" x="0" y="0" width="340" height="350" rx="12"/>
  <text class="caps" x="16" y="26">FOUR BOUNDARIES OF FRIEND</text>

  <g class="node blue">
    <rect x="16" y="42" width="308" height="64" rx="6"/>
    <text class="b" x="30" y="64">1. 单向性</text>
    <text class="small" x="30" y="88">A 声明 B 为友元，A 不能访问 B 私有成员</text>
  </g>
  <g class="node teal">
    <rect x="16" y="118" width="308" height="64" rx="6"/>
    <text class="b" x="30" y="140">2. 不可传递</text>
    <text class="small" x="30" y="164">A 授权 B，B 授权 C，C 仍不是 A 的友元</text>
  </g>
  <g class="node orange">
    <rect x="16" y="194" width="308" height="64" rx="6"/>
    <text class="b" x="30" y="216">3. 不可继承</text>
    <text class="small" x="30" y="240">基类友元无权访问派生类新增的私有成员</text>
  </g>
  <g class="node violet">
    <rect x="16" y="270" width="308" height="64" rx="6"/>
    <text class="b" x="30" y="292">4. 不受区块限制</text>
    <text class="small" x="30" y="316">friend 写在任何访问区块效果完全一致</text>
  </g>
</svg>
```

其中“不可继承”在工程里尤其合理。`HealthChecker` 之所以能检查 `HttpServer` 的 `m_name` 和 `m_port`，是因为 `HttpServer` 向上转型成了 `const Server&`，它读的依然是基类部分；但它无权直接触碰 `HttpServer` 自己新增的私有成员 `m_doc_root`。否则，任何一个基类的友元都能绕过派生类的意愿，随意窥探未来所有子类的内部状态，封装将彻底失效。

## 小结

把今天运算符重载与友元的两条主线合在一起，日常编码只需要做三次简单判断：

- **选成员还是非成员**：左操作数是当前类自身，写成成员函数；左操作数是标准库流或其他类型（如 `cout << obj`），写成非成员函数。
- **定返回与 `const`**：不改自身加 `const`、`+` 按值返回新副本、`+=` 返回 `*this` 引用、`[]` 成对提供普通版和 `const` 版。
- **判要不要写 `friend`**：能用现有 `public` 接口完成的普通外部函数不加 `friend`；确实需要向少数内部协作者开放私有状态时，由数据持有方单向声明 `friend`。
