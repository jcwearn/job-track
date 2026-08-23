# Vendored assets

htmx is served from this binary rather than a CDN. The tracker runs on a
tailnet with no inbound internet path, so a CDN reference would be a script tag
that simply never resolves.

The version is in the filename, which is what lets these be served with
`Cache-Control: immutable` — a new version is a new path.

| File | Source | SHA-384 |
|---|---|---|
| `htmx-2.0.10.min.js` | https://unpkg.com/htmx.org@2.0.10/dist/htmx.min.js | `H5SrcfygHmAuTDZphMHqBJLc3FhssKjG7w/CeCpFReSfwBWDTKpkzPP8c+cLsK+V` |

To verify:

```bash
openssl dgst -sha384 -binary static/vendor/htmx-2.0.10.min.js | openssl base64 -A
```

Renovate deliberately does not manage this file. A regex manager could rewrite
the version string in `layout.templ`, but it cannot rename a file, so every
bump it opened would be a broken build. Use `make vendor-htmx` instead.
