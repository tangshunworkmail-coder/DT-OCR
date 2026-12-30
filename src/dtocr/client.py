"""[INPUT]: SDK configuration, source documents, and recognition backends.
[OUTPUT]: Reusable DTOCR session with readiness checks and document results.
[POS]: Owns the layout predictor and region worker queues for the CLI and HTTP API.
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
"""

import json
from dataclasses import asdict
from functools import cached_property
from itertools import islice
from pathlib import Path
from tempfile import TemporaryDirectory
from threading import RLock

from . import __version__
from .backend.scheduler import EndpointPool
from .config import DTOCRConfig
from .io.pages import render
from .io.visualization import draw_layout
from .layout.detector import LAYOUT_BATCH_SIZE
from .pipeline import TASKS, Pipeline
from .schema import Document, output_stem


class DTOCR:
    def __init__(self, config: DTOCRConfig | None = None):
        self.config = config or DTOCRConfig()
        self._pipeline = Pipeline(self.config)
        self._lock = RLock()
        self._pool = None

    def __enter__(self):
        with self._lock:
            if self._pool is None:
                cfg = self.config
                local = None
                if cfg.cpu_model is not None:
                    from .backend.transformers_cpu import TransformersRecognizer

                    local = TransformersRecognizer(cfg.cpu_model)
                pool = EndpointPool(cfg.urls, cfg.concurrency, api_key=cfg.api_key, local_recognizer=local)
                self._pool = pool.__enter__()
        return self

    def __exit__(self, *exc):
        self.close()

    def close(self):
        with self._lock:
            if self._pool is not None:
                self._pool.__exit__(None, None, None)
                self._pool = None

    def check_ready(self, *, layout=True):
        with self._lock:
            if self._pool is None:
                raise RuntimeError("Open a DTOCR session before checking readiness")
            if layout:
                self._pipeline.prepare()
            for client in self._pool.clients:
                models = client.with_options(timeout=5, max_retries=0).models.list()
                if self.config.model not in {model.id for model in models.data}:
                    raise RuntimeError(f"Backend does not serve {self.config.model}")

    @cached_property
    def _layout_id(self):
        if not self.config.layout_model:
            raise ValueError("Document mode requires --layout-model or DTOCR_LAYOUT_MODEL")
        folder = Path(self.config.layout_model)
        return {name: (folder / name).stat().st_size for name in ("inference.yml", "inference.json", "inference.pdiparams")}

    def _metadata(self, source, task, visualize):
        cfg = self.config
        meta = dict(
            version=__version__,
            task=task,
            model=cfg.model,
            dpi=cfg.dpi,
            concurrency=cfg.concurrency,
            replicas=cfg.replicas,
            generation=asdict(cfg.generation),
            layout="document" if task == "document" else None,
            layout_files=self._layout_id if task == "document" else None,
            table_crop="adaptive-padding" if task == "document" else None,
            postprocess="markdown",
            page_rules=cfg.page_rules,
            source_size=Path(source).stat().st_size,
            source_mtime_ns=Path(source).stat().st_mtime_ns,
            visualize=visualize,
        )
        backend = cfg.urls
        if cfg.cpu_model is not None:
            weights = (cfg.cpu_model / "model.safetensors").stat()
            backend = ("transformers-cpu", weights.st_dev, weights.st_ino, weights.st_size, weights.st_mtime_ns)
            meta["recognition_backend"] = "transformers-cpu"
        meta["key"] = json.dumps([meta, backend], sort_keys=True)
        return meta

    def complete(self, source, target, *, task="document", visualize=False):
        """Resume when input and configuration match and every expected output exists."""
        target = Path(target)
        try:
            manifest = json.loads((target / "manifest.json").read_bytes())
            if manifest["key"] != self._metadata(source, task, visualize)["key"]:
                return False
            files = manifest["files"]
            stem = output_stem(source)
            data = target / (stem + ".json")
            if not data.resolve().is_relative_to(target.resolve()):
                return False
            result = json.loads(data.read_bytes())
            if result["metadata"]["key"] != manifest["key"] or result["source"] != Path(source).name:
                return False
            count = len(result["pages"])
            if not count or count != result["page_count"]:
                return False
            expected = {stem + ".md", stem + ".json"}
            for i in range(1, count + 1):
                expected.add(f"pages/page_{i:04d}.md")
                if visualize:
                    expected.add(f"visualization/page_{i:04d}.jpg")
            return expected == set(files) and all(
                (target / name).resolve().is_relative_to(target.resolve()) and (target / name).is_file()
                for name in files
            )
        except (KeyError, ValueError, OSError, TypeError, AttributeError):
            return False

    def parse(self, source, *, task="document", visualize=False) -> Document:
        if task not in TASKS:
            raise ValueError(f"Expected one of {TASKS}")
        path = Path(source)
        if not path.is_file():
            raise FileNotFoundError(path)
        # A Paddle predictor is stateful. Region requests within a batch run concurrently.
        with self._lock:
            if self._pool is None:
                with self:
                    return self.parse(path, task=task, visualize=visualize)
            meta = self._metadata(path, task, visualize)
            pages, previews = [], []
            with TemporaryDirectory(prefix="dtocr-") as tmp:
                images = render(path, Path(tmp), self.config)
                try:
                    batch_size = LAYOUT_BATCH_SIZE if task == "document" else 4
                    while batch := list(islice(images, batch_size)):
                        parsed = self._pipeline.batch(batch, task, self._pool, len(pages) + 1)
                        for image, page in zip(batch, parsed, strict=True):
                            if visualize:
                                previews.append(draw_layout(image, page))
                            pages.append(page)
                            image.unlink()
                finally:
                    images.close()
            meta["blank_pages"] = [p.page_id for p in pages if not p.markdown.strip()]
            meta["empty_regions"] = sum(not b.content for p in pages for b in p.blocks if b.type != "skip")
            return Document(self.config.model, path.name, pages, meta, previews)
