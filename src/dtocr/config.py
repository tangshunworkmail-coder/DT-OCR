"""[INPUT]: Environment defaults, layout device names, and the served model name.
[OUTPUT]: Document and generation settings for local CPU and HTTP recognition.
[POS]: Configuration shared by the CLI, SDK, and document HTTP API.
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
"""

import os
from dataclasses import dataclass, field
from pathlib import Path
from urllib.parse import urlsplit

from .backend.launcher import MODEL
from .layout.detector import normalize_layout_device


@dataclass(frozen=True)
class Generation:
    temperature: float = 0
    top_p: float = 0.8
    presence_penalty: float = 0
    repetition_penalty: float = 1
    max_tokens: int = 16384
    request_timeout: int = 600
    retry_presence_penalty: float = 1.5
    retry_same_character_run: int = 128
    retry_min_repeats: int = 8
    retry_min_repeated_chars: int = 512
    retry_min_ratio: float = 0.5
    retry_max_unit_chars: int = 256


@dataclass(frozen=True)
class DTOCRConfig:
    vllm_url: str = field(default_factory=lambda: os.getenv("DTOCR_VLLM_URL", "http://127.0.0.1:8000/v1"))
    model: str = field(default_factory=lambda: os.getenv("DTOCR_MODEL", MODEL))
    layout_model: str | Path | None = field(default_factory=lambda: os.getenv("DTOCR_LAYOUT_MODEL"))
    layout_device: str = field(default_factory=lambda: os.getenv("DTOCR_LAYOUT_DEVICE", "auto"))
    api_key: str | None = field(default_factory=lambda: os.getenv("DTOCR_API_KEY"), repr=False)
    concurrency: int = 64  # per endpoint
    dpi: int = 200
    max_pages: int = 1000
    max_pixels: int = 40_000_000
    generation: Generation = field(default_factory=Generation)
    page_rules: bool = True
    cpu_model: Path | None = None

    @property
    def urls(self):
        if self.cpu_model is not None:
            return ()
        return tuple(v.strip().rstrip("/") for v in self.vllm_url.split(","))

    @property
    def replicas(self):
        return 1 if self.cpu_model is not None else len(self.urls)

    def __post_init__(self):
        if self.cpu_model is not None:
            path = Path(self.cpu_model).resolve()
            if not all((path / name).is_file() for name in ("config.json", "model.safetensors")):
                raise ValueError("--cpu-model requires a local DT-OCR checkpoint with config and safetensors")
            if self.concurrency != 1:
                raise ValueError("Local CPU recognition requires --concurrency 1")
            object.__setattr__(self, "cpu_model", path)
        for url in self.urls:
            u = urlsplit(url)
            if (
                u.scheme not in {"http", "https"}
                or not u.hostname
                or u.username is not None
                or u.query
                or u.fragment
                or u.port == 0
            ):
                raise ValueError("Use HTTP(S) vLLM base URLs without credentials or query parameters")
        if len(set(self.urls)) != len(self.urls) or not self.model.strip():
            raise ValueError("Specify distinct vLLM URLs and a model name")
        normalize_layout_device(self.layout_device)
        if not 1 <= self.concurrency <= 2048 or not 36 <= self.dpi <= 600:
            raise ValueError("Concurrency must be 1–2048, DPI must be 36–600")
        if (
            min(self.max_pages, self.max_pixels, self.generation.max_tokens, self.generation.request_timeout)
            < 1
        ):
            raise ValueError("Page, pixel, token and timeout limits must be positive")
