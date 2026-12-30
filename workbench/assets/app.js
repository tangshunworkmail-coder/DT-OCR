// [INPUT]: 依赖上传表单和任务状态地址。
// [OUTPUT]: 提供文件名反馈和待完成任务的状态刷新。
// [POS]: HTML 工作台的浏览器交互。
// [PROTOCOL]: 变更时更新此头部，然后检查 CLAUDE.md

const upload = document.querySelector("[data-upload]");
if (upload) {
  const file = upload.elements.file;
  const label = upload.querySelector("[data-file-label]");
  const button = upload.querySelector("button");
  file.addEventListener("change", () => {
    label.textContent = file.files[0]?.name ?? "选择文件";
  });
  upload.addEventListener("submit", () => {
    button.disabled = true;
    button.textContent = "正在上传…";
  });
  window.addEventListener("pageshow", () => {
    button.disabled = false;
    button.textContent = "开始识别 →";
  });
}

const pending = document.querySelector("[data-status-url]");
if (pending) {
  async function poll() {
    try {
      const response = await fetch(pending.dataset.statusUrl, {
        signal: AbortSignal.timeout(4000),
      });
      if (response.ok && (await response.json()) !== pending.dataset.jobState) {
        window.location.reload();
        return;
      }
    } catch {
      // A temporary disconnect leaves the current status visible.
    }
    window.setTimeout(poll, 2000);
  }
  window.setTimeout(poll, 1500);
}
