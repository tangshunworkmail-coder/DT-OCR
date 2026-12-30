"""[INPUT]: Multipart document uploads and SDK configuration.
[OUTPUT]: FastAPI app with JSON parsing results, readiness, and model info.
[POS]: HTTP boundary for the Go workbench and other document API clients.
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
"""

from contextlib import asynccontextmanager
from pathlib import Path
from tempfile import TemporaryDirectory
from typing import Literal

from fastapi import FastAPI, File, Form, HTTPException, Request, UploadFile
from fastapi.responses import JSONResponse

from .. import __version__
from ..client import DTOCR
from ..config import DTOCRConfig
from ..io.pages import SUFFIXES


def create_app(config=None, max_upload_mb=32):
    cfg = config or DTOCRConfig(max_pages=100)
    client = DTOCR(cfg)
    if max_upload_mb < 1:
        raise ValueError("Upload limit must be positive")
    limit = max_upload_mb * 1024 * 1024

    @asynccontextmanager
    async def lifespan(app):
        with client:
            if cfg.cpu_model is not None:
                client.check_ready(layout=bool(cfg.layout_model))
            yield

    app = FastAPI(title="DT-OCR", version=__version__, lifespan=lifespan)

    @app.middleware("http")
    async def check_size(request: Request, call_next):
        # Reject large declared bodies before multipart parsing. The byte count
        # in convert() also covers chunked bodies and exact file-size limits.
        length = request.headers.get("content-length")
        if length is not None and int(length) > limit + 64 * 1024:
            return JSONResponse({"detail": "Request exceeds upload limit"}, status_code=413)
        return await call_next(request)

    @app.get("/health")
    def health():
        return {"status": "ok"}

    @app.get("/ready")
    def ready():
        # The local models load before serving and stay available while the worker runs.
        if cfg.cpu_model is None:
            try:
                client.check_ready(layout=bool(cfg.layout_model))
            except Exception as exc:
                raise HTTPException(503, "Backend or configured layout model unavailable") from exc
        return {"status": "ready", "document": bool(cfg.layout_model)}

    @app.get("/model/info")
    def model_info():
        return {
            "model": cfg.model,
            "version": __version__,
            "replicas": cfg.replicas,
            "concurrency": cfg.concurrency,
            "layout": "document" if cfg.layout_model else None,
            "layout_device": cfg.layout_device if cfg.layout_model else None,
            "max_pages": cfg.max_pages,
            "max_upload_mb": max_upload_mb,
            "dpi": cfg.dpi,
        }

    def convert(file, task):
        filename = Path((file.filename or "").replace("\\", "/")).name
        suffix = Path(filename).suffix.lower()
        if suffix not in SUFFIXES:
            raise HTTPException(415, "Expected a PDF or image")
        if task == "document" and not cfg.layout_model:
            raise HTTPException(503, "No layout model configured for document parsing")
        with TemporaryDirectory(prefix="dtocr-upload-") as tmp:
            path = Path(tmp) / ("input" + suffix)
            size = 0
            with path.open("wb") as dst:
                while chunk := file.file.read(1024 * 1024):
                    size += len(chunk)
                    if size > limit:
                        raise HTTPException(413, "File exceeds configured limit")
                    dst.write(chunk)
            if not size:
                raise HTTPException(400, "Empty file")
            try:
                doc = client.parse(path, task=task)
                doc.source = filename
                return doc.to_dict()
            except ValueError as exc:
                raise HTTPException(422, "Invalid input or page dimensions") from exc
            except Exception as exc:
                raise HTTPException(502, "Document conversion failed") from exc

    @app.post("/parse")
    def parse(file: UploadFile = File(...)):
        return convert(file, "document")

    @app.post("/recognize")
    def recognize(file: UploadFile = File(...), task: Literal["text", "table", "formula"] = Form(...)):
        return convert(file, task)

    return app
