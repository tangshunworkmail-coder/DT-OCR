<div align="center">
<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/ant-group-title-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/ant-group-title.svg">
    <img src="docs/assets/ant-group-title.svg" alt="蚂蚁集团" width="68" height="68">
  </picture><br>
  DT-OCR-1.0
</h1>
<p><b>0.8B 参数的轻量级文档解析模型，支持文本、表格与公式识别。</b></p>
<p><a href="README.md">English</a> · <b>简体中文</b></p>
<p>
  <a href="MODEL_CARD.md"><img src="https://img.shields.io/badge/Model-0.8B-087F75" alt="模型卡 · 0.8B"></a>
  <a href="https://huggingface.co/inclusionAI/DT-OCR-1.0"><img src="https://img.shields.io/badge/Hugging_Face-DT--OCR--1.0-FFD21E" alt="Hugging Face · inclusionAI/DT-OCR-1.0"></a>
  <img src="https://img.shields.io/badge/Technical_Report-Coming_Soon-B31B1B" alt="技术报告 · Coming Soon">
  <a href="docs/deployment.md"><img src="https://img.shields.io/badge/vLLM-0.17.0-3169A6" alt="部署指南 · vLLM 0.17.0"></a>
  <a href="benchmarks/omnidocbench/README_zh-CN.md"><img src="https://img.shields.io/badge/OmniDocBench-97.83-6854B7" alt="OmniDocBench · 97.83"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-2E7D32" alt="许可证 · Apache 2.0"></a>
</p>
</div>

**DT-OCR-1.0** 由**蚂蚁数字科技**研发，是基于 **Qwen3.5** 微调的文档解析模型，支持文本识别、数学公式转写和表格结构还原。解析 PDF 或图片时，**PP-DocLayoutV4** 先分析页面布局，确定各区块的位置和类别，再由 DT-OCR-1.0 逐块识别内容。解析结果按阅读顺序组织为 **Markdown** 文档，其中公式采用 LaTeX 格式，表格采用 HTML 格式。

**[快速开始](#快速开始)** · [模型下载](docs/download.md) · [效果展示](docs/gallery.md) · [使用指南](docs/usage.md)

## 🏆 评测亮点

- 🥇 **OmniDocBench v1.6**（1,651 页）综合得分 **97.83**，在本文对比中排名 **第 1**（公式 CDM **98.90**、表格 TEDS **97.11**、结构 TEDS **98.75**、Text Edit **0.0251**）。
- 🥈 **Real5-OmniDocBench** 综合得分 **94.07**，在对比的 18 个模型中排名 **第 2**（正文 **96.18**、公式 CDM **91.20**、表格 TEDS **94.81**、结构 TEDS **97.14**）。
- ⚡ 单张 A800 卡 160 并发下取得 **95.95** 双基准均分与 **4.09 pages/s** 吞吐，在精度与速度两项指标上均居对比模型首位；搭配 **HPS**（PaddleX High Stability Serving）吞吐进一步达到 **6.77 pages/s**（双基准均分 **95.94**）。
- 🧩 轻量级 **0.8B** 识别模型（基于 Qwen3.5 微调）搭配 **PP-DocLayoutV4**，支持多页 PDF、中英混排多栏文档解析，输出 HTML 表格与 LaTeX 公式。

以上文档解析成绩均采用两阶段解析流程。详细对比图与分项数据见下方[评测成绩](#评测成绩)，完整评测步骤见 [OmniDocBench 复现指南](benchmarks/omnidocbench/README_zh-CN.md)。

## 📰 最新动态

- **即将发布**：技术报告（Technical Report）即将发布，敬请期待。
- **2026-12-28**：模型权重发布至 [Hugging Face (`inclusionAI/DT-OCR-1.0`)](https://huggingface.co/inclusionAI/DT-OCR-1.0)，开源代码发布至 [GitHub](https://github.com/ant-research/DT-OCR)。
- **2026-12-21**：[DT-OCR-1.0 发布](CHANGELOG.md)，提供命令行工具、Python SDK、HTTP API 及 OmniDocBench v1.6 官方复现流程。

## 评测成绩

### OmniDocBench v1.6

DT-OCR-1.0 在 [OmniDocBench v1.6](benchmarks/omnidocbench/README_zh-CN.md)（1,651 页）模型对比中的综合得分**第一**，为 **97.83**。

| Model | Overall ↑ | Text Edit ↓ | Formula CDM ↑ | Table TEDS ↑ | Table TEDS-S ↑ |
|:---|---:|---:|---:|---:|---:|
| DT-OCR-1.0 | 97.83 | 0.0251 | 98.90 | 97.11 | 98.75 |

**[复现评测 →](benchmarks/omnidocbench/README_zh-CN.md#复现准备)**　查看数据准备、模型推理和官方评分步骤。

[![OmniDocBench v1.6 各模型综合得分及文本、公式、表格分项对比](docs/assets/omnidocbench-v1.6-comparison.png)](docs/assets/omnidocbench-v1.6-comparison.png)

### Real5-OmniDocBench

DT-OCR-1.0 的综合得分为 **94.07**，在对比图的 18 个模型中排名**第二**。

| 模型 | 综合 ↑ | 正文 ↑ | 公式 CDM ↑ | 表格 TEDS ↑ | 结构 TEDS ↑ |
|:---|---:|---:|---:|---:|---:|
| DT-OCR-1.0 | 94.07 | 96.18 | 91.20 | 94.81 | 97.14 |

PaddleOCR-VL-1.8 和 DT-OCR-1.0 的成绩由我们实测，其余 16 个模型的成绩均引自 [PaddleOCR-VL-1.8 模型卡](https://huggingface.co/PaddlePaddle/PaddleOCR-VL-1.8)中的 Real5-OmniDocBench 评测结果。

[![Real5-OmniDocBench 18 个模型综合得分对比](docs/assets/real5-omnidocbench-comparison.png)](docs/assets/real5-omnidocbench-comparison.png)

### 吞吐量与综合精度

DT-OCR-1.0 在 OmniDocBench v1.6 与 Real5-OmniDocBench 上的双基准均分为 **95.95**，160 并发下的推理吞吐量达到 **4.09 pages/s**，在精度与速度两项指标上均居对比模型首位；搭配 **HPS**（PaddleX 的 High Stability Serving 框架）部署时，吞吐量进一步达到 **6.77 pages/s**（双基准均分 **95.94**）。吞吐量在单张 A800 卡上采用同步推理（非异步方式）测试得到。

[![各模型双基准均分与 160 并发吞吐量对比](docs/assets/throughput-comparison.png)](docs/assets/throughput-comparison.png)

## 能力与示例

- **文档解析**　支持中英混排、多栏排版和多页 PDF，表格输出为 HTML，公式输出为 LaTeX。
- **区域识别**　可直接识别裁剪好的文本、表格或公式图片，跳过版面检测。

| 证券研报与图表 | 双栏财务报表 | 英文论文摘要 | 跨栏表格与行内公式 |
|:---:|:---:|:---:|:---:|
| [![研报正文、侧栏和图表](docs/assets/research-report.png)](docs/assets/research-report.png) | [![双栏排列的四张财务报表](docs/assets/financial-statements.png)](docs/assets/financial-statements.png) | [![论文标题、作者和摘要](docs/assets/paper-abstract.png)](docs/assets/paper-abstract.png) | [![跨栏表格、双栏正文和行内公式](docs/assets/paper-columns.png)](docs/assets/paper-columns.png) |

## 快速开始

使用 Linux x86_64、Python 3.10 和一张 NVIDIA GPU，驱动需兼容 CUDA 12.8。下载脚本默认从 Hugging Face 拉取 [inclusionAI/DT-OCR-1.0](https://huggingface.co/inclusionAI/DT-OCR-1.0) 及 **PP-DocLayoutV4**（如需使用镜像站或本地权重目录，请参考[模型下载](docs/download.md)）。

### 1. 安装依赖、下载模型并启动服务

在 **终端 1** 进入仓库根目录，运行以下命令。看到 `DTOCR_VLLM_URL=...` 后，保持服务运行。

~~~bash
bash scripts/install.sh &&
bash scripts/download_models.sh &&
bash scripts/start.sh
~~~

### 2. 解析文档

在 **终端 2** 进入同一仓库根目录，将 `document.pdf` 替换为自己的 PDF 或图片路径。

~~~bash
source .venv/bin/activate
export DTOCR_LAYOUT_MODEL="$PWD/assets/layout"
dtocr parse document.pdf -o output --visualize --skip-existing
~~~

打开 `output/document/document.md` 查看解析结果，逐页标注图保存在 `output/document/visualization/` 中。

## 本地工作台

用 Go 工作台上传 PDF 或图片，逐页对照原件并导出 Markdown 或 JSON。启动识别服务后，在仓库根目录运行 `(cd workbench && go run . -data ../output/workbench)`。见[工作台启动指南](workbench/README_zh-CN.md)。

## 仓库内容

| 路径 | 内容 |
|:---|:---|
| [`examples/`](examples/) | 单图、多页 PDF、批量处理和 HTTP 调用示例 |
| [`docs/`](docs/) | [命令行与 Python SDK](docs/usage.md) · [部署与 Docker](docs/deployment.md) · [HTTP API](docs/api.md) |
| [`benchmarks/omnidocbench/`](benchmarks/omnidocbench/README_zh-CN.md) | 评测指标、推理脚本与官方评分流程 |

## 致谢

衷心感谢以下团队和开源项目对文档解析社区的贡献：

- **[PaddlePaddle / PaddleOCR](https://github.com/PaddlePaddle/PaddleOCR) 与 [PaddleX](https://github.com/PaddlePaddle/PaddleX) 团队**：感谢提供 **PP-DocLayoutV4** 版面分析模型、**PaddleX / HPS** 推理部署生态以及 **Real5-OmniDocBench** 评测基准。
- **[MinerU](https://github.com/opendatalab/MinerU)（OpenDataLab）团队**：感谢构建 **[OmniDocBench](https://github.com/opendatalab/OmniDocBench)** 评测基准与官方评分体系，以及在开源文档解析领域的持续贡献。

[模型卡](MODEL_CARD.md) · [开发指南](docs/development.md) · [许可证](LICENSE) · [法律说明](LEGAL.md)
