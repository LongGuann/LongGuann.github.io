# AGENTS.md

这是一个用 Go 写的静态博客（见 `README.md`）。文章在 `content/posts/`，框架代码在 `src/`、`templates/`、`static/`、`scripts/`。

## 写或改博客文章时

动笔之前先读这三个 skill，写作过程中按它们来：

- `.claude/skills/post-writing/SKILL.md`：文章的逻辑链组织与语言风格。
- `.claude/skills/post-components/SKILL.md`：文章能用的组件和确切语法（元数据、公式、代码、`data`、`chart`、`echarts`、`mermaid`、`sketch`、`stats`……）。
- `.claude/skills/post-diagrams/SKILL.md`：示意图风格、好图标准和画图流程。

写完后在本地预览（`http://localhost:8080`）检查浅色、深色与移动端显示效果。

## 改框架代码时

确保 `go vet ./...`、`go test ./...`、`gofmt -l src/` 无输出，`go build -o bin/blog ./src && ./bin/blog` 能完整构建；改了 CLI 同步更新 `README.md`。提交保持原子。

## 推送与部署

执行 `./scripts/sync.sh "提交说明"` 或推送到 `main` 会触发 GitHub Actions（`.github/workflows/pages.yml`）：运行测试、构建静态站点并部署到 GitHub Pages（`https://longguann.github.io`）。
