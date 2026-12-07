package web

import "embed"

// Assets 包含面板网页和导出自检页所需的文件。
//
//go:embed favicon.png *.html *.css *.js
var Assets embed.FS
