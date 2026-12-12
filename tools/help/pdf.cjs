// Prints docs/manual/lounge-{user,admin}-manual.html (made by build.py) to
// PDF with page numbers. Needs Playwright's Chromium:
//
//   NODE_PATH=/path/to/node_modules PLAYWRIGHT_BROWSERS_PATH=… node tools/help/pdf.cjs
//
// The admin manual describes how the server is run and secured: keep its PDF
// with the server's files, not on a public site.

const path = require("path");
const { chromium } = require("playwright");

(async () => {
  const dir = path.join(__dirname, "..", "..", "docs", "manual");
  const browser = await chromium.launch();
  try {
    for (const kind of ["user", "admin"]) {
      const page = await browser.newPage();
      // Only local files: the manual has no scripts and loads nothing else.
      await page.route(/^(?!file:)/, (r) => r.abort());
      await page.goto("file://" + path.join(dir, `lounge-${kind}-manual.html`), { waitUntil: "load" });
      await page.pdf({
        path: path.join(dir, `lounge-${kind}-manual.pdf`),
        format: "Letter",
        printBackground: true,
        displayHeaderFooter: true,
        headerTemplate: "<span></span>",
        footerTemplate: `<div style="font:8px sans-serif;color:#777;width:100%;padding:0 16mm;display:flex;justify-content:space-between">
          <span>Lounge ${kind === "user" ? "user" : "admin"} guide</span><span><span class="pageNumber"></span> / <span class="totalPages"></span></span></div>`,
        margin: { top: "16mm", bottom: "18mm", left: "16mm", right: "16mm" },
      });
      await page.close();
      console.log(`docs/manual/lounge-${kind}-manual.pdf`);
    }
  } finally {
    await browser.close();
  }
})().catch((e) => { console.error(e); process.exit(1); });
