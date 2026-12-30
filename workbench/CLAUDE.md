module: workbench/
level: L2
parent: ../CLAUDE.md
members:
  main.go: 组装本地 HTTP 服务、SQLite 和串行 OCR worker
  ocr.go: 发起 multipart 请求并校验 DT-OCR 文档结果
  store.go: 在 SQLite 存储原件、任务、识别结果及重试状态
  web.go: 注册上传、任务、原件、预览和导出路由
  index.html: 工作台上传、任务状态和逐页核对模板
  assets/: 模板内嵌的浏览器样式和交互
  workbench_test.go: 验证上传、任务重试、重启恢复和结果导出
  README.md: 工作台启动、部署及验证
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
