module: src/dtocr/backend/
level: L2
parent: ../CLAUDE.md
members:
  __init__.py: Python 子包入口。
  launcher.py: 拉起 vLLM 副本并报告服务地址。
  scheduler.py: 对 HTTP 副本或本机 CPU 识别器调度区域请求。
  transformers_cpu.py: 从本机权重生成区块文本与 token 统计。
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
