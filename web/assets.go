package web

import "embed"

// Assets 包含面板网页和导出自检页所需的文件。
//
//go:embed favicon.png index.html app.css app.js instances.js workspace.js routes.js console_tools.js rank_editor.js monitor.js joincheck.html joincheck.js
var Assets embed.FS
