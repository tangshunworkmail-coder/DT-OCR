module: workbench/
level: L2
parent: ../CLAUDE.md
members:
  main.go: 组装本地 HTTP 服务、SQLite、启动探测和串行 OCR worker
  ocr.go: 发起 multipart 请求，校验文档结果与可导出的识别元数据
  upstream.go: 探测 DT-OCR 就绪状态，读取上传和页数限制
  store.go: 迁移 SQLite 模式，独立存取任务、原件和结果
  web.go: 注册上传、任务、原件、预览和导出路由
  index.html: 工作台上传、任务状态和逐页核对模板
  assets/: 模板内嵌的浏览器样式和交互
  go.mod: Go 工作台模块和依赖版本
  go.sum: 工作台依赖校验和
  workbench_test.go: 验证上传、任务重试、分页、静态资源和结果导出
  main_test.go: 验证端口、目录锁与 SIGTERM 退出
  ocr_test.go: 验证上游探测、限制和解析失败分类
  store_test.go: 验证数据库迁移、BLOB 隔离与写入故障恢复
  README.md: 英文工作台启动、验证与数据维护说明
  README_zh-CN.md: Apple Silicon CPU 安装及工作台启动、验证与数据维护说明
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
