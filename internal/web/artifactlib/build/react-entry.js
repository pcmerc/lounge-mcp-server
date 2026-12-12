import * as React from "react";
import * as ReactDOM from "react-dom";
import * as ReactDOMClient from "react-dom/client";
import * as JSXRuntime from "react/jsx-runtime";
window.LoungeLibs = Object.assign(window.LoungeLibs || {}, {
  "react": React, "react-dom": ReactDOM, "react-dom/client": ReactDOMClient, "react/jsx-runtime": JSXRuntime, "react/jsx-dev-runtime": JSXRuntime,
});
window.React = React; window.ReactDOM = Object.assign({}, ReactDOM, ReactDOMClient);
