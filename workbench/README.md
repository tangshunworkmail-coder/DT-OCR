# DT-OCR local workbench

[简体中文](README_zh-CN.md)

Upload a PDF, PNG, or JPEG in your browser, compare each page with its OCR result, and download Markdown or structured JSON. The Go workbench serves the browser UI and runs the job queue. The DT-OCR HTTP service parses documents.

## Start the OCR service

Follow the [deployment guide](../docs/deployment.md) to set up PP-DocLayoutV4 and the DT-OCR vLLM backend. From the repository root on the OCR host, run the following commands.

~~~bash
source .venv/bin/activate
export DTOCR_LAYOUT_MODEL="$PWD/assets/layout"
export DTOCR_VLLM_URL=http://127.0.0.1:8000/v1
dtocr doctor
dtocr serve
~~~

Check readiness from a second terminal. The response should be `{"status":"ready","document":true}`.

~~~bash
curl -fsS http://127.0.0.1:8080/ready
~~~

If the OCR service runs on a remote host accessible over SSH, use `ssh -N -L 8080:127.0.0.1:8080 ocr-host` to forward it to your machine.

## Run or build the workbench

Use Go 1.25 or newer. Run the following commands from the repository root.

~~~bash
(cd workbench && go run . -upstream http://127.0.0.1:8080 -data ../output/workbench)
~~~

Open <http://127.0.0.1:8090>. Use `-port`, `-data`, and `-timeout` to set the listening port, data directory, and per-job OCR timeout. Use `-port 0` to choose a free port. The process prints the bound URL.

To build and run a standalone binary from the repository root, use the following commands.

~~~bash
mkdir -p dist
(cd workbench && CGO_ENABLED=0 go build -trimpath -o ../dist/dtocr-workbench .)
./dist/dtocr-workbench -upstream http://127.0.0.1:8080 -data output/workbench
~~~

## Files and jobs

- At startup the workbench checks `/ready` and `/model/info`. It shows the startup status and effective limits on the home page. Restart the workbench after changing the OCR service settings.
- The upload cap is the smaller of the service limit and 32 MiB. The page limit comes from the service and is checked before recognition by DT-OCR and again on receipt by the workbench. If model information is unavailable, the workbench uses 20 MiB and 30 pages. Images must be single-page. OCR responses are limited to 32 MiB.
- The workbench runs one job at a time and queues up to eight waiting jobs. The browser refreshes active job status automatically. Reopening the workbench after an exit preserves the queue and marks previously running jobs as interrupted.
- Temporary failures such as a lost connection can be retried. A timeout at the workbench can leave the upstream request running. If DT-OCR reports that the layout model is missing, configure it and upload the document again.
- The preview renders tables and displays formulas as LaTeX text. Use the browser’s built-in viewer to inspect the PDF original. JSON export includes block coordinates and supported provenance fields such as the OCR model, DPI, and generation settings.

## Local data and backup

The launch commands above store SQLite data in `output/workbench/workbench.sqlite3` at the repository root. With no `-data` flag, `output/workbench` is relative to the directory where you start the process. Point `-data` at the original directory when upgrading. The workbench migrates existing databases on startup. Before upgrading, leave disk space for the database copy and SQLite rollback journal created during migration.

Originals and results are retained indefinitely. Stop the workbench before copying the whole data directory as a backup. To clear the workbench, stop it and move the data directory to a separate backup location, then start the workbench with the same `-data` value to create an empty database. To restore a backup, stop the workbench, move the current directory aside, and put the backup at the path specified by `-data`.

## Verify

From the repository root, run the following checks in the Go module.

~~~bash
(
  cd workbench &&
  go build ./... &&
  go vet ./... &&
  go test -race ./... &&
  gofmt -l . &&
  go mod tidy -diff
)
~~~

The regression tests use simulated OCR responses. For a deployment check with the configured backend, upload a representative single-page file and a multipage PDF. Verify page count, reading order, table values, and formulas.
