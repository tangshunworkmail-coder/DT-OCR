module: src/dtocr/recognition/
level: L2
parent: ../CLAUDE.md
members:
  __init__.py: Python 子包入口。
  cropping.py: 根据区域和页几何裁剪并缩放图像。
  prompts.py: 文本、表格、公式及公式重试指令。
  recognize.py: 调度区块识别，转换表格并重试异常结果。
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
