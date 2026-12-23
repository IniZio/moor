package web

// reportStyle is the one stylesheet of a markdown report. It sits inside the rendered document because the sandbox the
// document is served under allows no style from anywhere else.
const reportStyle = `
:root{color-scheme:light dark;--fg:#1f2328;--muted:#59636e;--bg:#fff;--soft:#f6f8fa;--line:#d1d9e0;--link:#0969da;--accent:#0969da;--code:#eff1f3}
@media (prefers-color-scheme:dark){:root{--fg:#e6edf3;--muted:#9198a1;--bg:#0d1117;--soft:#151b23;--line:#3d444d;--link:#4493f8;--accent:#4493f8;--code:#262c36}}
*{box-sizing:border-box}
html{-webkit-text-size-adjust:100%}
body{margin:0;background:var(--bg);color:var(--fg);font:16px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"Helvetica Neue",Arial,"Noto Sans",sans-serif;overflow-wrap:break-word}
main{max-width:72rem;margin:0 auto;padding:2rem 1.25rem 4rem}
main>:first-child{margin-top:0}
main>p,main>ul,main>ol,main>blockquote{max-width:56rem}
h1,h2,h3,h4,h5,h6{margin:1.8em 0 .6em;line-height:1.25;font-weight:600}
h1{font-size:1.9em;padding-bottom:.3em;border-bottom:1px solid var(--line)}
h2{font-size:1.45em;padding-bottom:.3em;border-bottom:1px solid var(--line)}
h3{font-size:1.2em}
h4{font-size:1em}
h5,h6{font-size:.9em;color:var(--muted)}
p,ul,ol,blockquote,pre,details,table{margin:0 0 1em}
a{color:var(--link);text-decoration:none}
a:hover{text-decoration:underline}
ul,ol{padding-left:1.6em}
li+li{margin-top:.25em}
li>ul,li>ol{margin:.25em 0 0}
li:has(>input[type=checkbox]){list-style:none;margin-left:-1.4em}
input[type=checkbox]{margin:0 .5em 0 0;vertical-align:-.1em}
blockquote{padding:.1em 1em;color:var(--muted);border-left:.25em solid var(--line)}
blockquote>:last-child{margin-bottom:0}
hr{height:1px;margin:2em 0;border:0;background:var(--line)}
code,kbd,samp{font:.875em ui-monospace,SFMono-Regular,"SF Mono",Menlo,Consolas,"Liberation Mono",monospace}
:not(pre)>code{padding:.15em .4em;border-radius:.35em;background:var(--code)}
pre{padding:1em;overflow:auto;border-radius:.5em;background:var(--soft);border:1px solid var(--line);line-height:1.45}
pre code{padding:0;background:none;font-size:.85em}
img,video{max-width:100%;height:auto;border-radius:.4em}
p>img:only-child{border:1px solid var(--line)}
table{display:block;width:max-content;max-width:100%;overflow-x:auto;border-collapse:separate;border-spacing:0;border:1px solid var(--line);border-radius:.5em;font-size:.94em;line-height:1.45}
th,td{padding:.55em .8em;border-right:1px solid var(--line);border-bottom:1px solid var(--line);vertical-align:top;text-align:left}
th:last-child,td:last-child{border-right:0}
table:not(:has(td:last-child :is(img,video))) :is(th,td):last-child{position:sticky;right:0;box-shadow:-1px 0 0 var(--line)}
table:not(:has(td:last-child :is(img,video))) td:last-child{background:var(--bg)}
tbody tr:last-child td{border-bottom:0}
th{background:var(--soft);font-weight:600;white-space:nowrap}
tbody tr:nth-child(even) td{background:color-mix(in srgb,var(--soft) 55%,transparent)}
table:not(:has(td:last-child :is(img,video))) tbody tr:nth-child(even) td:last-child{background:color-mix(in srgb,var(--soft) 55%,var(--bg))}
td img{display:block;max-width:100%;max-height:22rem;width:auto;margin:.3em 0;border:1px solid var(--line)}
td:has(img){min-width:14rem}
td code{white-space:pre-wrap}
details{border:1px solid var(--line);border-radius:.5em;padding:.2em .9em}
details[open]{padding-bottom:.4em}
summary{margin:0 -.9em;padding:.45em .9em;cursor:pointer;font-weight:600}
details[open]>summary{border-bottom:1px solid var(--line);margin-bottom:.7em}
del{color:var(--muted)}
::selection{background:color-mix(in srgb,var(--accent) 30%,transparent)}
`
