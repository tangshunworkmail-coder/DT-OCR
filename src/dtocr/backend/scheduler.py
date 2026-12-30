"""[INPUT]: OpenAI endpoint configuration or a local recognizer, and region requests.
[OUTPUT]: Bounded region queues and completion responses for initial requests and retries.
[POS]: Schedules recognition for the SDK and benchmark entry points.
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
"""

import csv
import json
import os
import threading
import time
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import ExitStack

import httpx
from openai import BadRequestError, DefaultHttpxClient, OpenAI


class EndpointPool:
    _TOKENIZER_RACE_RETRIES = 3

    def __init__(self, urls, concurrency, work=None, api_key=None, *, local_recognizer=None):
        if local_recognizer is None and (not urls or concurrency < 1):
            raise ValueError("Provide at least one endpoint and a positive concurrency")
        if local_recognizer is not None and (urls or concurrency != 1):
            raise ValueError("A local recognizer requires one worker and no HTTP endpoints")
        self.urls = tuple(urls)
        self.local_recognizer = local_recognizer
        self.replicas = 1 if local_recognizer is not None else len(self.urls)
        self.api_key = api_key or "not-needed"
        self.limit = concurrency
        self.work = work
        self.stack = ExitStack()
        self.lock = threading.Lock()
        self.active = Counter()
        self.peak = Counter()
        self.count = Counter()

    def __enter__(self):
        self.start = time.monotonic()
        try:
            enter = self.stack.enter_context
            self.writer = None
            if self.work is not None:
                self.writer = csv.writer(
                    enter((self.work / "requests.csv").open("x", newline="", buffering=1))
                )
                self.writer.writerow(
                    ["gpu", "page_index", "region", "start_ns", "end_ns", "concurrent", "success", "tokens"]
                )
            self.clients = []
            for url in self.urls:
                # Do not relay user documents via ambient proxy settings.
                limits = httpx.Limits(
                    max_connections=max(100, self.limit),
                    max_keepalive_connections=min(max(20, self.limit), 256),
                )
                transport = enter(DefaultHttpxClient(trust_env=False, limits=limits))
                self.clients.append(
                    enter(
                        OpenAI(
                            base_url=url,
                            api_key=self.api_key,
                            http_client=transport,
                            max_retries=2,
                            timeout=300,
                        )
                    )
                )
            self.queues = [enter(ThreadPoolExecutor(max_workers=self.limit)) for _ in range(self.replicas)]
            return self
        except BaseException:
            self.stack.close()
            raise

    def submit(self, fn, gpu, *args):
        return self.queues[gpu].submit(fn, gpu, *args)

    @staticmethod
    def _is_tokenizer_race(exc: BadRequestError) -> bool:
        return "already borrowed" in str(exc).lower()

    def request(self, gpu, page, region, **kwargs):
        with self.lock:
            start = time.time_ns()
            self.active[gpu] += 1
            concurrent = self.active[gpu]
            self.peak[gpu] = max(concurrent, self.peak[gpu])
        response = None
        try:
            if not 1 <= concurrent <= self.limit:
                raise RuntimeError(f"Recognition concurrency exceeded on worker {gpu}")
            if self.local_recognizer is not None:
                response = self.local_recognizer.complete(**kwargs)
                return response
            for attempt in range(self._TOKENIZER_RACE_RETRIES + 1):
                try:
                    response = self.clients[gpu].chat.completions.create(**kwargs)
                    return response
                except BadRequestError as exc:
                    if attempt >= self._TOKENIZER_RACE_RETRIES or not self._is_tokenizer_race(exc):
                        raise
                    time.sleep(0.05 * (2**attempt))
        finally:
            with self.lock:
                self.active[gpu] -= 1
                self.count[gpu] += 1
                tokens = getattr(getattr(response, "usage", None), "completion_tokens", None)
                if self.writer is not None:
                    self.writer.writerow(
                        [
                            gpu,
                            page,
                            region,
                            start,
                            time.time_ns(),
                            concurrent,
                            int(response is not None),
                            tokens,
                        ]
                    )

    def __exit__(self, exc_type, exc, tb):
        self.stack.close()
        if self.work is None:
            return
        stats = dict(
            limit=self.limit,
            peak=dict(self.peak),
            requests=dict(self.count),
            elapsed=time.monotonic() - self.start,
            batch_invariant=os.getenv("VLLM_BATCH_INVARIANT", "0"),
        )
        (self.work / "concurrency.json").write_text(json.dumps(stats, indent=2))
