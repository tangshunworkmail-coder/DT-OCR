"""[INPUT]: Page crops, recognition prompts, and a backend worker pool.
[OUTPUT]: Region content with OTSL conversion and bounded correction passes.
[POS]: Shared recognition stage for the SDK and benchmark pipeline.
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
"""

import base64
import json
from concurrent.futures import as_completed
from copy import deepcopy
from io import BytesIO

from tqdm import tqdm

from ..postprocess.formula import formula_syntax_issue
from ..postprocess.otsl import convert_otsl_to_html
from ..postprocess.repetition_guard import analyze_repetition
from .cropping import TABLE_PAD_LTRB, crop_paddlex_region, fit_image
from .prompts import FORMULA_RETRY_INSTRUCTION, PROMPTS


def recognize_regions(all_data, pool, output_dir, args, cropper, *, model, progress=False, strict=True):
    read_rgb, crop_by_boxes = cropper
    log = print if progress else lambda *args: None
    region_tasks = []
    for i, page in enumerate(all_data):
        for j, region in enumerate(page["layout_result"]):
            task = region["task_type"]
            if task != "skip":
                region_tasks.append((i, j, page["image_path"], region["bbox_2d"], PROMPTS[task]))
    log(f"Total regions to recognize: {len(region_tasks)}")

    def recognize(gpu, data_idx, region_idx, img_path, bbox, prompt, presence_penalty):
        page = all_data[data_idx]
        image = crop_paddlex_region(
            img_path,
            region=page["layout_result"][region_idx],
            geometry=page["crop_geometry"],
            read_rgb=read_rgb,
            crop_by_boxes=crop_by_boxes,
            page_regions=page["layout_result"],
            table_pad=TABLE_PAD_LTRB,
        )
        with image:
            buf = BytesIO()
            fit_image(image)
            image.save(buf, format="PNG")
        payload = base64.b64encode(buf.getvalue()).decode("utf-8")
        content = [
            {"type": "text", "text": prompt},
            {"type": "image_url", "image_url": {"url": f"data:image/png;base64,{payload}"}},
        ]
        response = pool.request(
            gpu,
            data_idx,
            region_idx,
            model=model,
            messages=[{"role": "user", "content": content}],
            temperature=args.temperature,
            top_p=args.top_p,
            presence_penalty=presence_penalty,
            max_tokens=args.max_tokens,
            timeout=args.request_timeout,
            extra_body={
                "repetition_penalty": args.repetition_penalty,
                "chat_template_kwargs": {"enable_thinking": False},
            },
        )
        choice = response.choices[0]
        result = (choice.message.content or "").strip()
        metadata = {
            "finish_reason": getattr(choice, "finish_reason", None),
            "completion_tokens": getattr(getattr(response, "usage", None), "completion_tokens", None),
        }
        return bool(result), result or "empty response", metadata

    def repetition_analysis(result, metadata):
        return analyze_repetition(
            result,
            finish_reason=metadata.get("finish_reason"),
            same_character_run=args.retry_same_character_run,
            min_repeats=args.retry_min_repeats,
            min_repeated_chars=args.retry_min_repeated_chars,
            min_ratio=args.retry_min_ratio,
            max_unit_chars=args.retry_max_unit_chars,
        )

    def store_result(data_idx, region_idx, result):
        region = all_data[data_idx]["layout_result"][region_idx]
        if region.get("task_type") == "table":
            try:
                result = convert_otsl_to_html(result)
            except Exception:
                pass
        region["merged"] = result

    done_count, fail_count = 0, 0
    retry_tasks = []
    primary_results = {}
    # Requests are assigned by region order, not by completion time.
    futures = {}
    formula_futures = {}
    for task_index, task in enumerate(region_tasks):
        didx, ridx, img_path, bbox, prompt = task
        gpu = task_index % pool.replicas
        f = pool.submit(
            recognize,
            gpu,
            didx,
            ridx,
            img_path,
            bbox,
            prompt,
            args.presence_penalty,
        )
        futures[f] = (task, gpu)

    pbar = tqdm(total=len(region_tasks), desc="VLM inference", unit="region", disable=not progress)
    for f in as_completed(futures):
        task, gpu = futures[f]
        didx, ridx, img_path, bbox, prompt = task
        try:
            ok, result, metadata = f.result()
        except Exception as e:
            if strict:
                raise RuntimeError(f"Recognition failed on page {didx + 1}, region {ridx}") from e
            ok, result, metadata = False, str(e), {}
        if ok:
            done_count += 1
            region = all_data[didx]["layout_result"][ridx]
            issue = formula_syntax_issue(result) if region.get("task_type") == "formula" else None
            if issue:
                retry_prompt = prompt.rstrip() + "\n" + FORMULA_RETRY_INSTRUCTION
                future = pool.submit(
                    recognize,
                    gpu,
                    didx,
                    ridx,
                    img_path,
                    bbox,
                    retry_prompt,
                    args.presence_penalty,
                )
                formula_futures[future] = (task, result, metadata, issue)
            else:
                analysis = repetition_analysis(result, metadata)
                if analysis["suspicious"]:
                    primary_results[(didx, ridx)] = {
                        "result": result,
                        "metadata": metadata,
                        "analysis": analysis,
                    }
                    retry_tasks.append(task)
            store_result(didx, ridx, result)
        else:
            all_data[didx]["layout_result"][ridx]["merged"] = ""
            fail_count += 1
            log(f"FAIL: {img_path} r{ridx} -> {result}")
        pbar.update(1)
        pbar.set_postfix(done=done_count, fail=fail_count)
    pbar.close()

    # Keep the original response before applying either type of retry.
    primary_all_data = deepcopy(all_data)
    if formula_futures:
        log(f"  Formula retries: {len(formula_futures)} region(s) triggered")
    for future in as_completed(formula_futures):
        task, original, metadata, issue = formula_futures[future]
        didx, ridx, img_path, _, _ = task
        try:
            ok, result, retry_metadata = future.result()
        except Exception as error:
            ok, result, retry_metadata = False, str(error), {}
        retry_issue = formula_syntax_issue(result) if ok else None
        if ok and retry_issue is None and retry_metadata.get("finish_reason") == "length":
            retry_issue = "truncated_formula"
        if ok and retry_issue is None:
            if repetition_analysis(result, retry_metadata)["suspicious"]:
                retry_issue = "repetitive_formula"
        adopted = ok and retry_issue is None
        if adopted:
            store_result(didx, ridx, result)
        region = all_data[didx]["layout_result"][ridx]
        region["vlm_formula_retry"] = {
            "adopted": adopted,
            "primary": {"result": original, "issue": issue, "metadata": metadata},
            "retry": {
                "result": result if ok else None,
                "error": None if ok else result,
                "issue": retry_issue,
                "metadata": retry_metadata,
            },
        }
        outcome = "ADOPT" if adopted else "KEEP_PRIMARY"
        log(f"[FORMULA RETRY:{outcome}] {img_path} r{ridx} primary={issue}")

    retry_report = {
        "enabled": True,
        "config": {
            "primary_presence_penalty": args.presence_penalty,
            "retry_presence_penalty": args.retry_presence_penalty,
            "repetition_penalty": args.repetition_penalty,
            "same_character_run": args.retry_same_character_run,
            "min_repeats": args.retry_min_repeats,
            "min_repeated_chars": args.retry_min_repeated_chars,
            "min_ratio": args.retry_min_ratio,
            "max_unit_chars": args.retry_max_unit_chars,
        },
        "regions": [],
    }
    retry_success = 0
    retry_adopted = 0
    retry_still_suspicious = 0
    retry_failed = 0

    log(
        "  Repetition retry: "
        f"{len(retry_tasks)} region(s) triggered; "
        f"presence_penalty {args.presence_penalty} -> {args.retry_presence_penalty}"
    )
    futures = {}
    for task_index, task in enumerate(retry_tasks):
        didx, ridx, img_path, bbox, prompt = task
        gpu = task_index % pool.replicas
        future = pool.submit(
            recognize,
            gpu,
            didx,
            ridx,
            img_path,
            bbox,
            prompt,
            args.retry_presence_penalty,
        )
        futures[future] = task

    pbar = tqdm(total=len(retry_tasks), desc="Repetition retry", unit="region", disable=not progress)
    for future in as_completed(futures):
        task = futures[future]
        didx, ridx, img_path, bbox, prompt = task
        primary = primary_results[(didx, ridx)]
        try:
            retry_ok, retry_result, retry_metadata = future.result()
        except Exception as error:
            retry_ok, retry_result, retry_metadata = False, str(error), {}

        retry_analysis = repetition_analysis(retry_result, retry_metadata) if retry_ok else None
        region = all_data[didx]["layout_result"][ridx]
        retry_formula_issue = (
            formula_syntax_issue(retry_result) if retry_ok and region.get("task_type") == "formula" else None
        )
        adopted = bool(
            retry_ok
            and retry_analysis is not None
            and not retry_analysis["suspicious"]
            and retry_formula_issue is None
        )
        if retry_ok:
            retry_success += 1
        else:
            retry_failed += 1
        if adopted:
            retry_adopted += 1
            store_result(didx, ridx, retry_result)
        else:
            if retry_ok:
                retry_still_suspicious += 1
            store_result(didx, ridx, primary["result"])

        retry_record = {
            "image_path": img_path,
            "region_index": ridx,
            "task_type": region.get("task_type"),
            "bbox_2d": bbox,
            "adopted": adopted,
            "primary": {
                "metadata": primary["metadata"],
                "analysis": primary["analysis"],
            },
            "retry": {
                "success": retry_ok,
                "error": None if retry_ok else retry_result,
                "metadata": retry_metadata,
                "analysis": retry_analysis,
            },
        }
        if retry_formula_issue is not None:
            retry_record["retry"]["formula_issue"] = retry_formula_issue
        region["vlm_repetition_retry"] = {
            "adopted": adopted,
            "primary_reasons": primary["analysis"]["reasons"],
            "primary_finish_reason": primary["metadata"].get("finish_reason"),
            "retry_success": retry_ok,
            "retry_reasons": (retry_analysis["reasons"] if retry_analysis is not None else []),
            "retry_finish_reason": retry_metadata.get("finish_reason"),
        }
        retry_report["regions"].append(retry_record)
        outcome = "ADOPT" if adopted else "KEEP_PRIMARY"
        retry_reasons = retry_analysis["reasons"] if retry_analysis is not None else [retry_result]
        log(
            f"[RETRY:{outcome}] {img_path} r{ridx} "
            f"primary={primary['analysis']['reasons']} retry={retry_reasons}"
        )
        pbar.update(1)
    pbar.close()

    retry_report["summary"] = {
        "triggered": len(retry_tasks),
        "retry_success": retry_success,
        "adopted": retry_adopted,
        "retry_still_suspicious": retry_still_suspicious,
        "retry_failed": retry_failed,
    }
    retry_report["regions"].sort(key=lambda record: (record["image_path"], record["region_index"]))
    if output_dir is None:
        return primary_all_data
    retry_report_path = output_dir / "repetition_retry_report.json"
    retry_report_path.write_text(
        json.dumps(retry_report, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )
    log(
        "  Repetition retry done: "
        f"triggered={len(retry_tasks)}, success={retry_success}, "
        f"adopted={retry_adopted}, still_suspicious={retry_still_suspicious}, "
        f"failed={retry_failed}"
    )
    log(f"  Repetition retry report: {retry_report_path}")
    log(f"  VLM done: {done_count} success, {fail_count} failures")

    return primary_all_data
