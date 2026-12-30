"""[INPUT]: Rendered pages, layout settings, and a region recognition pool.
[OUTPUT]: Parsed pages and terminal progress for local CPU recognition.
[POS]: Shared page adapter for layout, recognition, retries, and Markdown assembly.
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
"""

import os
from pathlib import Path

import numpy as np
from PIL import Image

from .layout.detector import build_detector, detect
from .postprocess.region import merge_page_to_markdown
from .recognition.cropping import load_paddlex_cropper, quad_floor_ceil_box
from .recognition.recognize import recognize_regions
from .schema import Block, Page

TASKS = ("document", "text", "formula", "table")
LAYOUT_CONFIG = {"classes": {"text": 0.15, "display_formula": 0.15, "image": 0.45}, "split": True}


def _rgb(path):
    with Image.open(path) as im:
        return np.asarray(im.convert("RGB"))


def _whole(image, boxes, mode, **options):
    return [{"img": image}]


def _single(path, task):
    with Image.open(path) as im:
        w, h = im.size
    block = dict(
        index=0,
        task_type=task,
        label="display_formula" if task == "formula" else task,
        bbox_2d=[0, 0, 1000, 1000],
        order=1,
        polygon_px=[[0, 0], [w, 0], [w, h], [0, h]],
    )
    return dict(
        images=[str(path)],
        layout_result=[block],
        image_size=[w, h],
        layout_shape_mode="auto",
        page_correction=None,
    )


def page_result(index, data, *, page_rules=True):
    regions = data["layout_result"]
    w, h = data["crop_geometry"]["image_size"]
    blocks = []
    for r in regions:
        points = r["polygon_px"]
        blocks.append(
            Block(
                id=r["index"],
                type=r["task_type"],
                label=r["label"],
                bbox=quad_floor_ceil_box(points, w, h),
                polygon_px=points,
                reading_order=r.get("order"),
                layout_score=r.get("score"),
                content=r.get("merged") or "",
                retries=[k for k in ("vlm_formula_retry", "vlm_repetition_retry") if k in r],
            )
        )
    return Page(index, w, h, merge_page_to_markdown(regions, page_rules=page_rules) or "", blocks)


class Pipeline:
    def __init__(self, config):
        self.config = config
        self.detector = self.cropper = None

    def prepare(self):
        if self.detector is not None:
            return
        directory = self.config.layout_model
        if not directory or not (Path(directory) / "inference.yml").is_file():
            raise ValueError("Set --layout-model or DTOCR_LAYOUT_MODEL to the layout model directory")
        os.environ.setdefault("PADDLE_PDX_DISABLE_MODEL_SOURCE_CHECK", "True")
        try:
            self.cropper = load_paddlex_cropper()
            self.detector = build_detector(
                Path(directory), LAYOUT_CONFIG, device=self.config.layout_device
            )
        except ImportError as exc:
            raise RuntimeError(
                "Document parsing requires dtocr[layout] and PaddlePaddle (GPU recommended, or CPU)"
            ) from exc

    def batch(self, paths, task, pool, start):
        if task == "document":
            self.prepare()
            rows = [(i, {"images": [str(path)]}) for i, path in enumerate(paths)]
            inputs = [item for _, item in detect(rows, self.detector)]
            cropper = self.cropper
        else:
            inputs = [_single(path, task) for path in paths]
            cropper = (_rgb, _whole)
        pages = [
            dict(
                image_path=row["images"][0],
                layout_result=row["layout_result"],
                crop_geometry={k: row[k] for k in ("image_size", "layout_shape_mode", "page_correction")},
            )
            for row in inputs
        ]
        recognize_regions(
            pages, pool, None, self.config.generation, cropper, model=self.config.model,
            progress=self.config.cpu_model is not None,
        )
        return [
            page_result(i, data, page_rules=self.config.page_rules)
            for i, data in enumerate(pages, start)
        ]
