<div align="center">
<h1 align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/ant-group-title-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/ant-group-title.svg">
    <img src="docs/assets/ant-group-title.svg" alt="Ant Group" width="68" height="68">
  </picture><br>
  DT-OCR-1.0
</h1>
<p><b>A lightweight 0.8B OCR model for text, tables and formulas.</b></p>
<p><b>English</b> · <a href="README_zh-CN.md">简体中文</a></p>
<p>
  <a href="MODEL_CARD.md"><img src="https://img.shields.io/badge/Model-0.8B-087F75" alt="Model card · 0.8B"></a>
  <a href="https://huggingface.co/inclusionAI/DT-OCR-1.0"><img src="https://img.shields.io/badge/Hugging_Face-DT--OCR--1.0-FFD21E" alt="Hugging Face · inclusionAI/DT-OCR-1.0"></a>
  <img src="https://img.shields.io/badge/Technical_Report-Coming_Soon-B31B1B" alt="Technical Report · Coming Soon">
  <a href="docs/deployment.md"><img src="https://img.shields.io/badge/vLLM-0.17.0-3169A6" alt="Deployment · vLLM 0.17.0"></a>
  <a href="benchmarks/omnidocbench/README.md"><img src="https://img.shields.io/badge/OmniDocBench-97.83-6854B7" alt="OmniDocBench · 97.83"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-2E7D32" alt="License · Apache 2.0"></a>
</p>
</div>

**DT-OCR-1.0** is developed by **Ant Digital Technologies**. It is a document parsing model fine-tuned from **Qwen3.5** to recognize text, transcribe mathematical formulas and reconstruct table structures. For PDFs and images, **PP-DocLayoutV4** analyzes the page layout to locate and classify each region. DT-OCR-1.0 then reads the contents of each region. The parser assembles the recognized content in reading order into a **Markdown** document, using LaTeX for formulas and HTML for tables.

**[Quick start](#quick-start)** · [Download models](docs/download.md) · [Gallery](docs/gallery.md) · [Usage](docs/usage.md)

## 🏆 Benchmark highlights

- 🥇 **97.83** overall on **OmniDocBench v1.6** (1,651 pages), ranked **#1** in the comparison on this page (Formula CDM **98.90**, Table TEDS **97.11**, Table TEDS-S **98.75**, Text Edit **0.0251**).
- 🥈 **94.07** overall on **Real5-OmniDocBench**, ranked **#2** among the 18 compared models (Text **96.18**, Formula CDM **91.20**, Table TEDS **94.81**, Table TEDS-S **97.14**).
- ⚡ **95.95** two-benchmark mean score at **4.09 pages/s** (concurrency 160) on a single A800 GPU, leading all compared models in both accuracy and throughput — reaching **6.77 pages/s** (**95.94** mean score) with **HPS** (PaddleX High Stability Serving).
- 🧩 Lightweight **0.8B** recognition model (fine-tuned from Qwen3.5) paired with **PP-DocLayoutV4** for multi-page PDFs, mixed Chinese/English layouts, HTML tables, and LaTeX formulas.

All document parsing results above use our two-stage pipeline. See [Benchmark results](#benchmark-results) for comparison charts and tables, and the [OmniDocBench reproduction guide](benchmarks/omnidocbench/README.md) for the evaluation procedure.

## 📰 News

- **Upcoming**: Technical report coming soon.
- **2026-12-28**: Model weights released on [Hugging Face (`inclusionAI/DT-OCR-1.0`)](https://huggingface.co/inclusionAI/DT-OCR-1.0) and open-source code published on [GitHub](https://github.com/ant-research/DT-OCR).
- **2026-12-21**: [DT-OCR-1.0 released](CHANGELOG.md) with a CLI, Python SDK, HTTP API, and official OmniDocBench v1.6 reproduction pipeline.

## Benchmark results

### OmniDocBench v1.6

DT-OCR-1.0 scores **97.83** overall in the [OmniDocBench v1.6](benchmarks/omnidocbench/README.md) comparison (1,651 pages).

| Model | Overall ↑ | Text Edit ↓ | Formula CDM ↑ | Table TEDS ↑ | Table TEDS-S ↑ |
|:---|---:|---:|---:|---:|---:|
| DT-OCR-1.0 | 97.83 | 0.0251 | 98.90 | 97.11 | 98.75 |

**[Reproduction guide →](benchmarks/omnidocbench/README.md#reproduction-setup)** Prepare the data, run inference and score predictions with the official evaluator.

[![OmniDocBench v1.6 comparison of overall, text, formula and table scores across models](docs/assets/omnidocbench-v1.6-comparison.png)](docs/assets/omnidocbench-v1.6-comparison.png)

### Real5-OmniDocBench

DT-OCR-1.0 scores **94.07** overall, ranking **second** among the 18 models in the comparison image.

| Model | Overall ↑ | Text ↑ | Formula CDM ↑ | Table TEDS ↑ | Table TEDS‑S ↑ |
|:---|---:|---:|---:|---:|---:|
| DT-OCR-1.0 | 94.07 | 96.18 | 91.20 | 94.81 | 97.14 |

We evaluated PaddleOCR-VL-1.8 and DT-OCR-1.0 ourselves. Scores for the other 16 models come from the Real5-OmniDocBench results in the [PaddleOCR-VL-1.8 model card](https://huggingface.co/PaddlePaddle/PaddleOCR-VL-1.8).

[![Real5-OmniDocBench overall scores for 18 models](docs/assets/real5-omnidocbench-comparison.png)](docs/assets/real5-omnidocbench-comparison.png)

### Throughput and accuracy

DT-OCR-1.0 achieves a **95.95** two-benchmark mean score (OmniDocBench v1.6 and Real5-OmniDocBench) at a throughput of **4.09 pages/s** (concurrency 160), leading all compared models in both accuracy and speed. With **HPS** (PaddleX's High Stability Serving framework), DT-OCR-1.0 further reaches **6.77 pages/s** at a **95.94** mean score. Throughput is measured on a single A800 GPU using synchronous inference (rather than asynchronous inference).

[![Two-benchmark mean score versus throughput at concurrency 160 across models](docs/assets/throughput-comparison.png)](docs/assets/throughput-comparison.png)

## Capabilities and examples

- **Document parsing** handles mixed Chinese and English text, multiple columns and multi-page PDFs. Tables use HTML and formulas use LaTeX.
- **Region recognition** reads cropped text, tables or formulas directly, skipping layout detection.

| Equity research | Financial statements | Paper abstract | Tables and inline math |
|:---:|:---:|:---:|:---:|
| [![Research report with a sidebar and chart](docs/assets/research-report.png)](docs/assets/research-report.png) | [![Four financial tables in two columns](docs/assets/financial-statements.png)](docs/assets/financial-statements.png) | [![Paper title, authors and abstract](docs/assets/paper-abstract.png)](docs/assets/paper-abstract.png) | [![Full-width table above two columns with inline math](docs/assets/paper-columns.png)](docs/assets/paper-columns.png) |

## Quick start

Use Linux x86_64, Python 3.10 and one NVIDIA GPU with a CUDA 12.8-compatible driver. The download script fetches [inclusionAI/DT-OCR-1.0](https://huggingface.co/inclusionAI/DT-OCR-1.0) from Hugging Face and **PP-DocLayoutV4** automatically (see [model downloads](docs/download.md) for mirrors or local weight overrides).

### 1. Install dependencies, download models and start the server

In **terminal 1**, run these commands from the repository root. When you see `DTOCR_VLLM_URL=...`, leave the server running.

~~~bash
bash scripts/install.sh &&
bash scripts/download_models.sh &&
bash scripts/start.sh
~~~

### 2. Parse a document

Open **terminal 2** at the same repository root and replace `document.pdf` with the path to your PDF or image.

~~~bash
source .venv/bin/activate
export DTOCR_LAYOUT_MODEL="$PWD/assets/layout"
dtocr parse document.pdf -o output --visualize --skip-existing
~~~

Open `output/document/document.md` to read the result. You can view the annotated pages in `output/document/visualization/`.

## Local workbench

Upload PDFs or images, compare the OCR results with the original page, and export Markdown or JSON. Start the workbench with `(cd workbench && go run . -data ../output/workbench)` after starting the OCR service. See the [workbench setup guide](workbench/README.md).

## Repository guide

| Path | Contents |
|:---|:---|
| [`examples/`](examples/) | Single images, multi-page PDFs, batch processing and HTTP requests |
| [`docs/`](docs/) | [CLI and Python SDK](docs/usage.md) · [Deployment and Docker](docs/deployment.md) · [HTTP API](docs/api.md) |
| [`benchmarks/omnidocbench/`](benchmarks/omnidocbench/README.md) | Metrics, inference scripts and official scoring instructions |

## Acknowledgements

We sincerely thank the following teams and open-source projects for their contributions to the document parsing community:

- **[PaddlePaddle / PaddleOCR](https://github.com/PaddlePaddle/PaddleOCR) & [PaddleX](https://github.com/PaddlePaddle/PaddleX) team** — for **PP-DocLayoutV4**, the **PaddleX / HPS** serving ecosystem, and **Real5-OmniDocBench**.
- **[MinerU](https://github.com/opendatalab/MinerU) (OpenDataLab) team** — for **[OmniDocBench](https://github.com/opendatalab/OmniDocBench)**, its official evaluation suite, and their open-source work in document parsing.

[Model card](MODEL_CARD.md) · [Development](docs/development.md) · [License](LICENSE) · [Legal notice](LEGAL.md)
