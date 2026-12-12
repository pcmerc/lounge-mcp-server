#!/bin/sh
# Rebuilds the bundled preview libraries from an npm install that has
# react, react-dom, typescript, tailwindcss, highlight.js, marked, mermaid
# and d3 (NM points at its node_modules). Run from this folder.
set -e
NM=${NM:-./node_modules}
ES="$NM/.bin/esbuild"
OUT=..
export NODE_PATH="$NM"
"$ES" react-entry.js --bundle --minify --format=iife --define:process.env.NODE_ENV='"production"' --outfile=$OUT/react.min.js
"$ES" "$NM/typescript/lib/typescript.js" --minify --outfile=$OUT/typescript.min.js
"$ES" tw-entry.js --bundle --minify --format=iife --loader:.css=text --outfile=$OUT/tailwind.min.js
"$ES" hljs-entry.js --bundle --minify --format=iife --outfile=$OUT/hljs.min.js
"$ES" d3-entry.js --bundle --minify --format=iife --outfile=$OUT/d3.min.js
cp "$NM/marked/lib/marked.umd.js" $OUT/marked.min.js
cp "$NM/mermaid/dist/mermaid.min.js" $OUT/mermaid.min.js
sed -i "/^\/\/# sourceMappingURL=/d" $OUT/*.min.js
