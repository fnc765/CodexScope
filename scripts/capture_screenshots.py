#!/usr/bin/env python3
"""Generate the documentation screenshots from bundled synthetic data.

Requirements for documentation maintainers only:
  - Go 1.23+
  - Python 3.11+
  - Playwright for Python (`python -m pip install playwright`)
  - A Chromium executable, or a Playwright-managed Chromium installation

The production application does not depend on Python or Playwright. This script
uses the actual web/index.html, web/styles.css and web/app.js assets. It injects
the report generated from testdata/demo_codex_home so that screenshot creation
is deterministic and does not require a browser to access a local HTTP port.
"""

from __future__ import annotations

import argparse
import json
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

try:
    from playwright.sync_api import sync_playwright
except ImportError as exc:  # pragma: no cover - documentation helper
    raise SystemExit(
        "Playwright is required only for screenshot generation. "
        "Install it with: python -m pip install playwright"
    ) from exc


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "--chromium-path",
        help="Path to Chromium/Chrome. If omitted, the script tries PATH and then Playwright's browser.",
    )
    parser.add_argument(
        "--output",
        type=Path,
        help="Output directory. Default: docs/screenshots",
    )
    return parser.parse_args()


def generate_report(root: Path, report_path: Path) -> dict:
    command = [
        "go",
        "run",
        ".",
        "--codex-home",
        str(root / "testdata" / "demo_codex_home"),
        "--days",
        "0",
        "--include-archived",
        "--redact",
        "--export-json",
        str(report_path),
    ]
    subprocess.run(command, cwd=root, check=True)
    report = json.loads(report_path.read_text(encoding="utf-8"))
    version_file = root / "VERSION"
    if version_file.exists():
        report["version"] = version_file.read_text(encoding="utf-8").strip()
    return report


def build_document(root: Path, report: dict) -> str:
    html = (root / "web" / "index.html").read_text(encoding="utf-8")
    css = (root / "web" / "styles.css").read_text(encoding="utf-8")
    app = (root / "web" / "app.js").read_text(encoding="utf-8")

    html = html.replace(
        '<link rel="stylesheet" href="/styles.css">',
        f"<style>{css}</style>",
    )
    html = html.replace('  <script defer src="/app.js"></script>\n', "")

    # The screenshot document has no HTTP query string, so provide a local-only
    # placeholder token. API calls are replaced by the deterministic report.
    app = app.replace(
        "state.token = readToken();",
        "state.token = 'documentation-screenshot-token';",
    )
    report_json = json.dumps(report, ensure_ascii=False, separators=(",", ":"))
    mock_api = f"""
<script>
window.__CODEXSCOPE_REPORT__ = {report_json};
window.fetch = async function () {{
  return new Response(JSON.stringify(window.__CODEXSCOPE_REPORT__), {{
    status: 200,
    headers: {{"Content-Type": "application/json"}}
  }});
}};
</script>
"""
    html = html.replace("</head>", mock_api + "</head>")
    html = html.replace("</body>", f"<script>{app}</script></body>")
    return html


def chromium_path(explicit: str | None) -> str | None:
    if explicit:
        path = Path(explicit)
        if not path.is_file():
            raise SystemExit(f"Chromium executable not found: {path}")
        return str(path)
    for candidate in ("chromium", "chromium-browser", "google-chrome", "chrome"):
        resolved = shutil.which(candidate)
        if resolved:
            return resolved
    return None


def capture(root: Path, output: Path, document: str, executable: str | None) -> None:
    output.mkdir(parents=True, exist_ok=True)
    for old_file in output.glob("*.png"):
        old_file.unlink()

    with sync_playwright() as playwright:
        launch_kwargs: dict[str, object] = {
            "headless": True,
            "args": ["--no-sandbox", "--disable-dev-shm-usage", "--disable-gpu"],
        }
        if executable:
            launch_kwargs["executable_path"] = executable
        browser = playwright.chromium.launch(**launch_kwargs)
        page = browser.new_page(viewport={"width": 1440, "height": 1000}, device_scale_factor=1)
        page_errors: list[str] = []
        page.on("pageerror", lambda error: page_errors.append(str(error)))
        page.set_content(document, wait_until="domcontentloaded", timeout=20_000)
        page.wait_for_selector("#dashboard:not([hidden])", timeout=10_000)
        page.wait_for_function(
            "document.querySelector('#totalTokens').textContent.trim() !== '—'",
            timeout=10_000,
        )

        # Make the controls visually match the generated all-time report.
        page.locator("#daysSelect").evaluate("element => { element.value = '0'; }")
        page.locator("#archivedToggle").evaluate("element => { element.checked = true; }")
        page.locator("#redactToggle").evaluate("element => { element.checked = true; }")
        page.evaluate("document.body.classList.add('publication-mode')")
        page.wait_for_timeout(250)

        page.evaluate("window.scrollTo(0, 0)")
        page.screenshot(path=str(output / "01-dashboard-overview.png"), full_page=False)
        page.locator(".filter-bar").screenshot(path=str(output / "02-report-filters.png"))
        page.locator(".chart-panel").screenshot(path=str(output / "03-daily-token-trend.png"))
        page.locator("#sessionTable").locator(
            'xpath=ancestor::section[contains(@class,"panel")]'
        ).screenshot(path=str(output / "04-session-analysis.png"))
        page.locator("#commandRows").locator(
            'xpath=ancestor::section[contains(@class,"panel")]'
        ).screenshot(path=str(output / "05-auto-review-candidates.png"))
        page.locator(".topbar").screenshot(path=str(output / "07-toolbar-actions.png"))

        # Publication mode intentionally hides local diagnostics. Reveal only
        # this panel; the source report remains redacted synthetic data.
        page.evaluate("document.body.classList.remove('publication-mode')")
        page.locator("#redactToggle").evaluate("element => { element.checked = false; }")
        page.locator("section.panel.local-only").screenshot(
            path=str(output / "06-local-data-diagnostics.png")
        )

        browser.close()
        if page_errors:
            raise RuntimeError("JavaScript errors: " + "; ".join(page_errors))


def main() -> int:
    args = parse_args()
    root = Path(__file__).resolve().parents[1]
    output = (args.output or (root / "docs" / "screenshots")).resolve()
    with tempfile.TemporaryDirectory(prefix="codexscope-screenshots-") as temporary:
        report = generate_report(root, Path(temporary) / "report.json")
        document = build_document(root, report)
        capture(root, output, document, chromium_path(args.chromium_path))

    print(f"Generated screenshots in {output}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
