// Prints every string literal and template (holes as {n}) in the given JS files.
const fs = require("fs");
const acorn = require("/opt/node-tools/node_modules/acorn");
const walk = require("/opt/node-tools/node_modules/acorn-walk");
const out = { strings: [], patterns: [] };
for (const f of process.argv.slice(2)) {
  const src = fs.readFileSync(f, "utf8");
  const ast = acorn.parse(src, { ecmaVersion: "latest", sourceType: "module" });
  walk.full(ast, (n) => {
    if (n.type === "Literal" && typeof n.value === "string") out.strings.push(n.value);
    if (n.type === "TemplateLiteral") {
      if (!n.expressions.length) out.strings.push(n.quasis[0].value.cooked);
      else out.patterns.push(n.quasis.map((q, i) => q.value.cooked + (i < n.expressions.length ? `{${i}}` : "")).join(""));
    }
  });
}
console.log(JSON.stringify(out));
