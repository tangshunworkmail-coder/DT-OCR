"""[INPUT]: Local DT-OCR checkpoint and the pipeline's image and generation requests.
[OUTPUT]: Text, token usage, and finish reason for each recognized region.
[POS]: CPU recognition backend used by the SDK's single-worker pool.
[PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md
"""

import base64
from io import BytesIO
from time import monotonic

import torch
from openai.types.chat import ChatCompletion
from PIL import Image
from transformers import AutoModelForImageTextToText, AutoProcessor, LogitsProcessor


class PresencePenalty(LogitsProcessor):
    def __init__(self, prompt_length, penalty):
        self.prompt_length = prompt_length
        self.penalty = penalty

    def __call__(self, input_ids, scores):
        # The vLLM presence penalty applies once per generated token type.
        generated = input_ids[:, self.prompt_length:]
        seen = torch.zeros_like(scores, dtype=torch.bool).scatter_(1, generated, True)
        return scores - self.penalty * seen


class TransformersRecognizer:
    def __init__(self, checkpoint):
        self.processor = AutoProcessor.from_pretrained(checkpoint, local_files_only=True)
        self.model = AutoModelForImageTextToText.from_pretrained(
            checkpoint, local_files_only=True, use_safetensors=True, dtype=torch.float32
        ).to("cpu").eval()

    def complete(self, *, model, messages, temperature, top_p, presence_penalty, max_tokens, timeout, extra_body):
        started = monotonic()
        (message,) = messages
        prompt, image = message["content"]
        _, payload = image["image_url"]["url"].split(",", 1)
        with Image.open(BytesIO(base64.b64decode(payload, validate=True))) as source:
            with source.convert("RGB") as rgb:
                content = [prompt, {"type": "image", "image": rgb}]
                template = self.processor.apply_chat_template(
                    [{"role": message["role"], "content": content}],
                    tokenize=False,
                    add_generation_prompt=True,
                    **extra_body["chat_template_kwargs"],
                )
                inputs = self.processor(text=[template], images=[rgb], return_tensors="pt")

        prompt_length = inputs["input_ids"].shape[1]
        options = {"temperature": temperature, "top_p": top_p} if temperature > 0 else {}
        penalties = [PresencePenalty(prompt_length, presence_penalty)] if presence_penalty else None
        remaining = timeout - (monotonic() - started)
        if remaining <= 0:
            raise TimeoutError("CPU recognition exceeded the configured region timeout")
        with torch.inference_mode():
            output = self.model.generate(
                **inputs,
                max_new_tokens=max_tokens,
                max_time=remaining,
                do_sample=temperature > 0,
                repetition_penalty=extra_body["repetition_penalty"],
                logits_processor=penalties,
                **options,
            )
        if monotonic() - started >= timeout:
            raise TimeoutError("CPU recognition exceeded the configured region timeout")

        generated = output[:, prompt_length:]
        completion_tokens = generated.shape[1]
        result = self.processor.batch_decode(generated, skip_special_tokens=True)[0].strip()
        eos = self.model.generation_config.eos_token_id
        eos = [eos] if isinstance(eos, int) else (eos or [])
        stopped = completion_tokens < max_tokens or generated[0, -1].item() in eos
        return ChatCompletion(
            id="cpu",
            created=0,
            model=model,
            object="chat.completion",
            choices=[{
                "index": 0,
                "finish_reason": "stop" if stopped else "length",
                "message": {"role": "assistant", "content": result},
            }],
            usage={
                "prompt_tokens": prompt_length,
                "completion_tokens": completion_tokens,
                "total_tokens": prompt_length + completion_tokens,
            },
        )
