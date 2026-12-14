---
title: "C++ 范围 for 底层协议与动态数组演进：从手写裸指针容器到 std::vector"
description: "结合 DishMenu 动态菜单的裸指针实现与 std::vector 迁移排错，按因果链拆解倍增扩容、范围 for 编译器展开机制、半开区间与 const 重载，以及容器迁移陷阱与高频面试辨析。"
date: 2026-12-14
tag: "C++"
tags:
  - "C++"
  - "范围for"
  - "动态数组"
  - "vector"
---

手写一个动态数组容器并不复杂：在类里放一根裸指针 `Dish* dishes`，配两个整型 `capacity` 和 `count`，满容量时申请两倍空间、搬运旧元素、释放旧内存，整个增删查显就能跑通。只要再补上 4 行 `begin()` 和 `end()`，这个自定义类还能直接放进 C++11 的范围 `for` 循环里遍历。

但把这套能跑通的裸指针容器迁到 `std::vector` 时，却常常连续踩坑。比如代码突然报 `begin was not declared in this scope`，或者删完元素数量没变化，甚至在析构函数里多写了一句 `pop_back()` 埋下未定义行为。

这些看似零散的现象，底层都指向同一件事：**容器的内存所有权边界，与范围 `for` 依赖的半开迭代器协议 `[begin, end)`，必须保持单一数据源**。裸指针方案靠人手动同步容量、计数和生命周期，而 `std::vector` 已经接管了全部底层状态；一旦在迁移时混用两套心智模型，就会立刻出现编译报错或状态分裂。

下文按五个步骤依次拆解这条演进链条：

1. **手写动态数组基线**：理清双指标模型与倍增扩容机制，并揪出隐藏在手写裸指针容器里的两个常见隐患。
2. **范围 `for` 的底层展开协议**：拆开编译器的语法糖改写规则，说明半开区间、`const` 重载与元素绑定方式为什么缺一不可。
3. **迁移到 `std::vector` 的五类高频失误**：结合真实编译错误与逻辑缺陷，逐条定位从裸指针改写为标准容器时的断点。
4. **遵循 Rule of Zero 的干净重构**：给出无冗余状态的现代 `std::vector` 实现，并梳理 `emplace_back` 与 `reserve` 等工程细节。
5. **工程对照与高频面试辨析**：收拢扩容倍率、迭代器失效、拷贝控制规则与范围 `for` 悬空引用等核心考点。

## 一、手写动态数组基线：双指标模型与隐藏雷区

动态数组解决的核心问题是“编译期不知道元素总数，但运行期仍需要连续内存随机访问”。为了兼顾空间连续与插入效率，手写动态数组通常会维护三个成员：

- **`dishes`**：指向堆上连续内存首地址的裸指针。
- **`capacity`**：当前已向堆申请的槽位总数。
- **`count`**：当前实际存入的有效元素个数，恒满足 `0 <= count <= capacity`。

以一个菜品菜单管理器 `DishMenu` 为例，当 `count >= capacity` 时触发倍增扩容 `resize(capacity * 2)`。整个搬迁严格分为申请新块、逐个拷贝有效元素、释放旧块、更新指针与容量四步：

```cpp
void resize(int newCapacity) {
    if (newCapacity <= 0) newCapacity = 1;

    Dish* newDishes = new Dish[newCapacity];
    int copyCount = (count < newCapacity) ? count : newCapacity;
    for (int i = 0; i < copyCount; ++i) {
        newDishes[i] = dishes[i];
    }

    delete[] dishes;
    dishes = newDishes;
    capacity = newCapacity;
}
```

如果把扩容前后内存状态画出来，可以看到为什么 `count` 与 `capacity` 必须分开记录：

```sketch title="手写动态数组倍增扩容的内存搬迁路径" note="扩容只搬运有效区间 [0, count)，空余槽位留在尾部供后续追加。"
<svg viewBox="0 0 704 218">
  <rect class="panel" x="0" y="0" width="704" height="218" rx="12"/>
  <text class="caps" x="24" y="28">RESIZE(CAPACITY * 2) · ALLOCATE → COPY → DELETE[] → SWAP</text>

  <text class="small" x="24" y="68">旧堆块</text>
  <g class="node clay"><rect x="86" y="46" width="96" height="36" rx="5"/><text class="mid" x="134" y="64">dishes[0]</text></g>
  <g class="node clay"><rect x="186" y="46" width="96" height="36" rx="5"/><text class="mid" x="234" y="64">dishes[1]</text></g>
  <text class="small" x="296" y="68">count = 2, capacity = 2（已满）</text>

  <path class="edge" d="M134 82 V124" marker-end="url(#arrow)"/>
  <path class="edge" d="M234 82 V124" marker-end="url(#arrow)"/>
  <text class="small" x="252" y="108">仅拷贝有效区 [0, count)，随后 delete[] 旧堆块</text>

  <text class="small" x="24" y="150">新堆块</text>
  <g class="node teal"><rect x="86" y="128" width="96" height="36" rx="5"/><text class="mid" x="134" y="146">new[0]</text></g>
  <g class="node teal"><rect x="186" y="128" width="96" height="36" rx="5"/><text class="mid" x="234" y="146">new[1]</text></g>
  <g class="node plain"><rect x="286" y="128" width="96" height="36" rx="5"/><text class="small mid" x="334" y="146">空余槽位</text></g>
  <g class="node plain"><rect x="386" y="128" width="96" height="36" rx="5"/><text class="small mid" x="434" y="146">空余槽位</text></g>
  <text class="small" x="496" y="150">count = 2, capacity = 4</text>

  <text class="small" x="24" y="196">每次满容翻倍：插入 n 次的累计搬运次数不超过 2n，单次尾部追加的均摊时间复杂度为 O(1)。</text>
</svg>
<svg viewBox="0 0 340 282">
  <rect class="panel" x="0" y="0" width="340" height="282" rx="12"/>
  <text class="caps" x="16" y="26">倍增扩容四步路径</text>

  <text class="small" x="16" y="54">旧堆块（count=2, cap=2）</text>
  <g class="node clay"><rect x="16" y="64" width="148" height="34" rx="5"/><text class="mid" x="90" y="81">dishes[0]</text></g>
  <g class="node clay"><rect x="176" y="64" width="148" height="34" rx="5"/><text class="mid" x="250" y="81">dishes[1]</text></g>

  <path class="edge" d="M170 98 V128" marker-end="url(#arrow)"/>
  <text class="small mid" x="170" y="116">拷贝 [0, count) 后 delete[] 旧块</text>

  <text class="small" x="16" y="148">新堆块（count=2, cap=4）</text>
  <g class="node teal"><rect x="16" y="158" width="72" height="34" rx="5"/><text class="small mid" x="52" y="175">new[0]</text></g>
  <g class="node teal"><rect x="94" y="158" width="72" height="34" rx="5"/><text class="small mid" x="130" y="175">new[1]</text></g>
  <g class="node plain"><rect x="172" y="158" width="72" height="34" rx="5"/><text class="small mid" x="208" y="175">空槽</text></g>
  <g class="node plain"><rect x="250" y="158" width="74" height="34" rx="5"/><text class="small mid" x="287" y="175">空槽</text></g>

  <text class="small" x="16" y="222">先分配拷贝再释放旧块，避免内存泄漏。</text>
  <text class="small" x="16" y="242">插入 n 次总搬运 &lt; 2n，均摊 O(1)。</text>
</svg>
```

这套实现虽然能编译运行，但开启 `g++ -std=c++17 -Wall -Wextra` 后，会立刻暴露出两个容易被忽略的工程隐患：

1. **成员初始化列表次序告警（`-Wreorder`）**：类内声明顺序是 `dishes`、`capacity`、`count`，如果构造函数写成 `DishMenu() : capacity(0), count(0), dishes(nullptr)`，编译器依然严格按照**类内声明顺序**执行初始化。一旦某个成员的初始化依赖前一个成员的值，就会读到未初始化的垃圾值。
2. **缺失三法则（Rule of Three）导致双重释放**：类自己持有裸指针 `Dish* dishes` 并写了 `~DishMenu()` 释放它，却没有定义拷贝构造函数和拷贝赋值运算符（也没有 `= delete` 禁用）。一旦外部写出 `DishMenu copy = menu;`，编译器生成的默认浅拷贝会让两个对象指向同一块堆内存，离开作用域时先后 `delete[]`，直接触发双重释放崩溃。

## 二、范围 `for` 的底层协议：编译器到底生成了什么

手写数组跑通之后，一个自然的需求是让 `DishMenu` 支持 C++11 的范围 `for` 循环，比如在 `displayMenu() const` 里直接写出 `for (const auto& dish : *this)`。

范围 `for` 并不是给标准库容器开的后门，它只是一层编译期语法糖。C++17 标准下，下面这段代码：

```cpp
for (const auto& dish : range_expr) {
    // 循环体
}
```

会被编译器等价改写为：

```cpp
{
    auto&& __range = range_expr;
    auto __begin = __range.begin(); // 若无成员函数，再经 ADL 查找自由函数 begin(__range)
    auto __end   = __range.end();
    for (; __begin != __end; ++__begin) {
        const auto& dish = *__begin;
        // 循环体
    }
}
```

看清这段展开代码，自定义类接入范围 `for` 所需的全部条件就一目了然了。

### 1. 为什么 `end()` 必须是 `dishes + count`

因为原生指针天然支持 `!=`、`++` 和 `*` 解引用，对连续内存的动态数组来说，直接返回 `Dish*` 就是合法的随机访问迭代器。

但终点必须返回 `dishes + count`，构成**左闭右开的半开区间 `[dishes, dishes + count)`**。如果错写成 `dishes + capacity`，范围 `for` 会一路扫进未使用的尾部空槽，打印出大量空菜品，甚至在对象未初始化时触发未定义行为。

### 2. 为什么必须同时提供普通版与 `const` 版重载

`DishMenu` 里要同时写两组 `begin`/`end`：

```cpp
// 供普通对象遍历（允许修改元素）
Dish* begin() { return dishes; }
Dish* end() { return dishes + count; }

// 供 const 对象或 const 成员函数遍历（只读）
const Dish* begin() const { return dishes; }
const Dish* end() const { return dishes + count; }
```

在 `void displayMenu() const` 内部，`this` 的类型是 `const DishMenu*`，`*this` 是 `const DishMenu&`。如果类里只写了非 `const` 版本的 `begin()`/`end()`，编译器在 `displayMenu()` 中展开范围 `for` 时会拒绝调用非 `const` 成员函数，直接编译失败。

```sketch title="范围 for 的编译器展开规则与半开区间边界" note="const 上下文只匹配 const 重载；终点必须是最后一个有效元素的下一位。"
<svg viewBox="0 0 704 226">
  <rect class="panel" x="0" y="0" width="340" height="226" rx="12"/>
  <text class="caps" x="20" y="28">编译器展开协议</text>
  <g class="node blue">
    <rect x="20" y="44" width="300" height="36" rx="6"/>
    <text class="mono mid" x="170" y="62">for (const auto&amp; d : *this)</text>
  </g>
  <path class="edge" d="M170 80 V104" marker-end="url(#arrow)"/>
  <g class="node plain">
    <rect x="20" y="108" width="300" height="98" rx="6"/>
    <text class="mono" x="34" y="130">auto __b = __r.begin();</text>
    <text class="mono" x="34" y="150">auto __e = __r.end();</text>
    <text class="mono" x="34" y="170">for (; __b != __e; ++__b)</text>
    <text class="mono" x="34" y="190">  const auto&amp; d = *__b;</text>
  </g>

  <rect class="panel" x="364" y="0" width="340" height="226" rx="12"/>
  <text class="caps" x="384" y="28">半开区间 [BEGIN, END) 边界</text>
  <g class="node teal"><rect x="384" y="64" width="70" height="36" rx="5"/><text class="small mid" x="419" y="82">dish[0]</text></g>
  <g class="node teal"><rect x="458" y="64" width="70" height="36" rx="5"/><text class="small mid" x="493" y="82">dish[1]</text></g>
  <g class="node plain"><rect x="532" y="64" width="70" height="36" rx="5"/><text class="small mid" x="567" y="82">空槽</text></g>
  <g class="node plain"><rect x="606" y="64" width="70" height="36" rx="5"/><text class="small mid" x="641" y="82">空槽</text></g>

  <path class="edge" d="M419 130 V104" marker-end="url(#arrow)"/>
  <text class="mono small mid" x="419" y="146">begin()</text>

  <path class="edge" d="M532 130 V104" marker-end="url(#arrow)"/>
  <text class="mono small mid" x="532" y="146">end() ✓</text>
  <text class="small mid" x="532" y="164">dishes + count</text>

  <path class="edge hot" d="M676 130 V104" marker-end="url(#arrow)"/>
  <text class="accent mono small end" x="684" y="146">dishes + cap ✗</text>
  <text class="accent small end" x="684" y="164">越界扫入空槽</text>

  <text class="small" x="384" y="204">const 成员函数内遍历 *this 需 const 版 begin/end</text>
</svg>
<svg viewBox="0 0 340 318">
  <rect class="panel" x="0" y="0" width="340" height="148" rx="12"/>
  <text class="caps" x="16" y="26">编译器展开协议</text>
  <g class="node plain">
    <rect x="16" y="40" width="308" height="92" rx="6"/>
    <text class="mono" x="28" y="60">auto __b = __r.begin();</text>
    <text class="mono" x="28" y="80">auto __e = __r.end();</text>
    <text class="mono" x="28" y="100">for (; __b != __e; ++__b)</text>
    <text class="mono" x="28" y="120">  const auto&amp; d = *__b;</text>
  </g>

  <rect class="panel" x="0" y="164" width="340" height="154" rx="12"/>
  <text class="caps" x="16" y="190">半开区间 [BEGIN, END)</text>
  <g class="node teal"><rect x="16" y="204" width="72" height="34" rx="5"/><text class="small mid" x="52" y="221">dish[0]</text></g>
  <g class="node teal"><rect x="94" y="204" width="72" height="34" rx="5"/><text class="small mid" x="130" y="221">dish[1]</text></g>
  <g class="node plain"><rect x="172" y="204" width="72" height="34" rx="5"/><text class="small mid" x="208" y="221">空槽</text></g>
  <g class="node plain"><rect x="250" y="204" width="74" height="34" rx="5"/><text class="small mid" x="287" y="221">空槽</text></g>
  <text class="small" x="16" y="266">begin() = dishes · end() = dishes + count ✓</text>
  <text class="accent small" x="16" y="288">不可写成 dishes + capacity，否则读入无效槽位</text>
</svg>
```

### 3. 三种元素绑定方式与遍历期修改陷阱

展开代码里的 `const auto& dish = *__begin;` 也解释了元素声明的语义差别：

- **`for (auto dish : menu)`**：每次迭代都按值拷贝整个 `Dish`（含内部 `std::string` 堆分配），只读遍历时属于纯开销。
- **`for (const auto& dish : menu)`**：零拷贝只读引用，是日常遍历复合对象的默认首选。
- **`for (auto& dish : menu)`**：原地引用，适合直接修改元素字段（如统一给菜品打折）。

另外，注意展开代码里 `__end` 在循环开始前**只求值一次**。如果在范围 `for` 循环体内向当前容器 `addDish`（或 `push_back`）并触发扩容，旧堆块会被释放，循环里缓存的 `__begin` 和 `__end` 指针会全部变成悬空指针，继续自增解引用直接构成未定义行为。

## 三、向 `std::vector` 迁移时的五类高频失误

理解了手写动态数组的麻烦（要管 `new[]`/`delete[]`、要写扩容、还要补三法则），自然会把底层存储替换成 `std::vector`。但在实际改写过程中，如果不彻底告别裸指针心智，很容易同时踩中下面五个典型故障。

1. **元素类型写错，引发模板匹配失败**：把成员声明错写成 `std::vector<std::string> dishes;`，随后又执行 `dishes.push_back(Dish(name, price))` 并访问 `dishes[i].name`。编译器在 `push_back` 与 `.name` 两处都会直接报类型不匹配，正确类型应为 `std::vector<Dish>`。
2. **保留冗余 `count`/`capacity` 且预塞占位元素，制造双账本分裂**：构造函数里一边写 `count(0)`，一边又写成 `dishes(1, ...)`。此时 `dishes.size()` 已经是 `1`，而手工维护的 `count` 是 `0`。随着后续 `push_back`，有效数据全部错位，手工计数器与容器真实长度彻底脱节。
3. **在析构函数里手动调用 `dishes.pop_back()`**：这是最容易埋雷的习惯残留。`std::vector` 析构时会自动逆序析构所有元素并归还堆内存；在 `~DishMenu()` 里多写一句 `dishes.pop_back()`，不仅多余，而且一旦菜单为空（`dishes.empty() == true`），调用 `pop_back()` 属于**未定义行为**，会直接把内部尾指针减到缓冲区前面。
4. **删除操作只找到下标，忘记真正移除元素**：手写数组靠循环前移加 `count--` 完成删除；迁到 `std::vector` 后，如果删掉了前移循环却没补上 `dishes.erase(dishes.begin() + index)`，元素实际上根本没从容器里消失。
5. **删掉类自身的 `begin()`/`end()` 后，继续遍历 `*this`**：`std::vector` 自己有 `begin()`/`end()`，但把它包进 `DishMenu` 类之后，`DishMenu` 不会自动继承成员的迭代器接口。在成员函数里写 `for (const auto& dish : *this)` 时，编译器会报 `begin/end was not declared in this scope`。要么直接遍历成员 `for (const auto& dish : dishes)`，要么在 `DishMenu` 里显式转发 `dishes.begin()`/`dishes.end()`。

把这两套管理模型的职责边界摆在一起，就能看清迁移的本质不是“换一个成员变量名”，而是从 **Rule of Three/Five 切换到 Rule of Zero**：

```sketch title="手写裸指针管理与 std::vector 托管的职责边界对照" note="采用 std::vector 后，内存、容量、计数与拷贝语义全部交由成员对象托管。"
<svg viewBox="0 0 704 224">
  <rect class="panel" x="0" y="0" width="340" height="224" rx="12"/>
  <text class="caps" x="20" y="28">手写裸指针 · RULE OF THREE / FIVE</text>
  <g class="node clay"><rect x="20" y="44" width="300" height="34" rx="5"/><text class="mid" x="170" y="61">维护 dishes + capacity + count</text></g>
  <g class="node clay"><rect x="20" y="86" width="300" height="34" rx="5"/><text class="mid" x="170" y="103">手写 resize() 扩容搬运与 delete[]</text></g>
  <g class="node clay"><rect x="20" y="128" width="300" height="34" rx="5"/><text class="mid" x="170" y="145">必须手写析构 + 拷贝控制防 Double Free</text></g>
  <text class="small" x="20" y="190">每多管一份裸状态，就多一处不同步或泄漏风险</text>

  <rect class="panel" x="364" y="0" width="340" height="224" rx="12"/>
  <text class="caps" x="384" y="28">STD::VECTOR 托管 · RULE OF ZERO</text>
  <g class="node teal"><rect x="384" y="44" width="300" height="34" rx="5"/><text class="mid" x="534" y="61">单一成员：std::vector&lt;Dish&gt; dishes_</text></g>
  <g class="node teal"><rect x="384" y="86" width="300" height="34" rx="5"/><text class="mid" x="534" y="103">size() / capacity() / erase() 原生同步</text></g>
  <g class="node teal"><rect x="384" y="128" width="300" height="34" rx="5"/><text class="mid" x="534" y="145">不写自定义析构与拷贝，编译器默认即安全</text></g>
  <text class="small" x="384" y="190">类本身只关注业务逻辑，不再碰任何裸内存</text>
</svg>
<svg viewBox="0 0 340 314">
  <rect class="panel" x="0" y="0" width="340" height="148" rx="12"/>
  <text class="caps" x="16" y="26">手写裸指针 · RULE OF THREE / FIVE</text>
  <g class="node clay"><rect x="16" y="40" width="308" height="32" rx="5"/><text class="small mid" x="170" y="56">手工同步 dishes / capacity / count</text></g>
  <g class="node clay"><rect x="16" y="78" width="308" height="32" rx="5"/><text class="small mid" x="170" y="94">手写 resize()、~DishMenu() 与拷贝控制</text></g>
  <text class="small" x="16" y="132">状态分散，遗漏一处即引发泄漏或双重释放</text>

  <rect class="panel" x="0" y="164" width="340" height="150" rx="12"/>
  <text class="caps" x="16" y="190">STD::VECTOR · RULE OF ZERO</text>
  <g class="node teal"><rect x="16" y="204" width="308" height="32" rx="5"/><text class="small mid" x="170" y="220">唯一状态源：std::vector&lt;Dish&gt; dishes_</text></g>
  <g class="node teal"><rect x="16" y="242" width="308" height="32" rx="5"/><text class="small mid" x="170" y="258">无需自定义析构/拷贝，转发 begin/end 即可</text></g>
  <text class="small" x="16" y="296">彻底消除双账本与手写内存管理负担</text>
</svg>
```

## 四、遵循 Rule of Zero 的干净重构与性能细节

去掉冗余的 `capacity`、`count` 和多余的自定义析构函数，再转发迭代器接口，整个 `DishMenu` 会收缩成非常干净的现代 C++ 写法：

```cpp
#include <algorithm>
#include <cstddef>
#include <iostream>
#include <string>
#include <vector>

struct Dish {
    std::string name;
    double price = 0.0;

    Dish(std::string n, double p) : name(std::move(n)), price(p) {}
};

class DishMenu {
public:
    // 遵循 Rule of Zero：无需手写构造、析构与拷贝控制
    auto begin() { return dishes_.begin(); }
    auto end() { return dishes_.end(); }
    auto begin() const { return dishes_.begin(); }
    auto end() const { return dishes_.end(); }

    void reserve(std::size_t n) { dishes_.reserve(n); }

    void addDish(const std::string& name, double price) {
        dishes_.emplace_back(name, price);
    }

    bool removeDish(const std::string& name) {
        auto it = std::find_if(dishes_.begin(), dishes_.end(),
                               [&](const Dish& d) { return d.name == name; });
        if (it == dishes_.end()) return false;
        dishes_.erase(it);
        return true;
    }

    void displayMenu() const {
        if (dishes_.empty()) {
            std::cout << "(空)\n";
            return;
        }
        std::size_t idx = 1;
        for (const auto& dish : *this) {
            std::cout << idx++ << ". " << dish.name << " - ¥" << dish.price << '\n';
        }
    }

    std::size_t size() const noexcept { return dishes_.size(); }

private:
    std::vector<Dish> dishes_;
};
```

这段重构顺带用上了三个在工程与性能调优里常用的标准库习惯：

- **`emplace_back` 替代 `push_back(Dish(...))`**：`emplace_back` 在容器尾部未初始化的槽位上通过 placement `new` 直接原地构造 `Dish`，省去一次临时 `Dish` 对象的构造与移动析构。
- **`reserve(n)` 与 `resize(n)` 的区别**：`reserve(n)` 只预先扩充底层容量 `capacity`，不构造元素，也不改变 `size()`；`resize(n)` 会真正改变 `size()` 并默认构造或析构元素。如果预先知道要插入的大致数量，先调 `reserve(n)` 可以避免反复扩容与拷贝。
- **删除元素不会自动缩减 `capacity`**：`erase()` 和 `clear()` 只析构对象并减小 `size()`，底层分配的堆内存仍保留以便复用。若确实需要回收多余内存，可调用 C++11 的 `shrink_to_fit()`（非强制请求），或用经典的 `std::vector<Dish>(dishes_).swap(dishes_)` 强制交换压缩。

## 五、工程对照与高频面试辨析

把两种方案的核心特性收拢到一张表里，可以清晰看到标准库帮我们屏蔽了哪些复杂度：

```data title="手写裸指针动态数组与 std::vector 的核心维度对照" note="现代 C++ 应用层开发优先使用 std::vector；仅在底层学习或定制分配器时手写容器。"
对比维度 | 手写裸指针动态数组 | std::vector<T>
内存释放 | 需手写 ~T() 并严格配对 delete[] | 析构自动按逆序析构元素并归还内存
拷贝安全 | 默认浅拷贝易 Double Free，需补三/五法则 | 默认深拷贝与移动语义均自动成立（Rule of Zero）
长度与容量 | 需手工维护 count 与 capacity 防止脱节 | size() 与 capacity() 作为唯一状态源
扩容与异常安全 | 搬运中途抛异常易丢失状态 | 元素移动构造标记 noexcept 时强异常安全移动，否则退化为拷贝
范围 for 接入 | 需手写普通与 const 两版 begin()/end() | 原生提供迭代器；外层封装类按需转发即可
```

围绕动态数组、`std::vector` 与范围 `for`，技术面试中最常出现以下五个连环追问：

1. **为什么 `std::vector` 扩容按几何倍数（2 倍或 1.5 倍）增长，而不是每次固定加一个常数？**
   如果每次固定增加常数 $k$，插入 $n$ 个元素需要搬迁约 $n/k$ 次，总拷贝次数是 $O(n^2)$，均摊到每次插入是 $O(n)$。按固定倍数 $r > 1$ 扩容时，总搬迁次数构成等比数列，求和与 $n$ 成正比，均摊复杂度降为 $O(1)$。GCC libstdc++ 采用 2 倍扩容，MSVC 采用 1.5 倍扩容；1.5 倍的优势在于多次扩容后，前面释放的旧内存块之和最终可以大于新申请块的大小（因为 $1 + 1.5 + 1.5^2 > 1.5^3$），更有利于内存分配器复用先前释放的连续碎片。
2. **`std::vector` 的迭代器在什么情况下会失效？**
   分两类记最稳妥：第一，插入操作（`push_back`/`emplace_back`/`insert`）只要**触发了扩容**，整块内存搬迁，所有指向该容器的迭代器、指针和引用全部失效；若未触发扩容，仅插入点及之后的迭代器失效。第二，删除操作（`erase`）不会引发扩容，被删位置及之后的迭代器失效，前面的仍然有效；正确边遍历边删除的写法是用 `it = vec.erase(it)` 接收返回值。
3. **扩容搬运元素时，`std::vector` 什么时候调用移动构造，什么时候退化为拷贝构造？**
   为了维持 `push_back` 的**强异常安全保证**（若扩容中途抛异常，原容器保持完好），标准库使用 `std::move_if_noexcept`。只有当元素类型的移动构造函数声明了 **`noexcept`**（或该类型不可拷贝）时，`vector` 扩容才会移动元素；否则哪怕写了移动构造，只要漏写 `noexcept`，扩容也会退化为拷贝构造。
4. **范围 `for` 写 `for (auto x : get_obj().get_vec())` 为什么可能踩坑？**
   范围 `for` 底层只用 `auto&& __range = expr;` 延长**最外层表达式**返回临时对象的生命周期。如果 `get_obj()` 返回一个临时对象，而 `.get_vec()` 返回其内部成员的引用，这个引用指向的临时 `Obj` 会在初始化 `__range` 的分号处立刻析构，循环体随后访问的就是悬空引用（C++23 才通过 P2718R0 修复了这一生命周期延长规则）。在 C++17/20 中，最稳妥的做法是先把临时对象存到具名局部变量里，再对其成员做范围 `for`。
5. **什么时候该遵循 Rule of Zero，什么时候必须写 Rule of Three / Five？**
   只要类本身不直接拥有裸资源（裸指针、文件描述符、`mmap` 指针等），全部成员都用 `std::string`、`std::vector`、智能指针或 RAII 包装类承载，就应当遵循 **Rule of Zero**——不声明析构函数、拷贝和移动函数，让编译器自动生成最安全且高效的默认实现。只有当类本身就是底层资源封装者时，才手写析构函数，并同时显式定义或 `= delete` 拷贝与移动函数（Rule of Three / Five）。

回到开头那个迁移困局：无论是范围 `for` 报错还是迁移 `std::vector` 后出现双账本与未定义行为，根源都不在于语法难记，而在于是否把状态和所有权收拢到唯一数据源。理解编译器如何展开 `begin`/`end`，并放手让标准容器接管内存，代码才能既简短又安全。
