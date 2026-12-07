'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '..', 'web');
const forbidden = /恢复点|游戏服|实例|您|\p{Script=Han}[ \t]*[,:?!()]|[,:?!()]\p{Script=Han}/u;
const exceptions = new Map([
  // A142：游戏坐标沿用 (x, z)，括号和数值分段拼接。
  ['world.js', new Set([' · 中心 ('])]
]);

function scan(file, source) {
  const problems = [];
  function check(text, offset) {
    if (!forbidden.test(text) || exceptions.get(file)?.has(text)) return;
    problems.push(file + ':' + source.slice(0, offset).split('\n').length + ' ' + text.trim());
  }
  function javascript(code, offset) {
    // 注释和正则中的汉字可能是游戏日志原文，只检查引号内的文字。
    const tokens = /\/\/[^\n]*|\/\*[\s\S]*?\*\/|(?:[=(,:;!]|\breturn)\s*\/(?![/*])(?:\\.|\[(?:\\.|[^\]\\])*\]|[^/\\\n])+\/[a-z]*|"(?:\\[\s\S]|[^"\\\n])*"|'(?:\\[\s\S]|[^'\\\n])*'|`(?:\\[\s\S]|[^`\\])*`/g;
    for (const m of code.matchAll(tokens)) {
      if (/^['"`]/.test(m[0])) check(m[0].slice(1,-1), offset + m.index);
    }
  }
  if (file.endsWith('.js')) javascript(source, 0);
  else {
    const markup = /<!--[\s\S]*?-->|<(script|style)\b[^>]*>([\s\S]*?)<\/\1\s*>|<\/?[a-z!](?:"[^"]*"|'[^']*'|[^'"<>])*>|[^<]+/gid;
    const attrs = /\s(title|aria-label|aria-description|aria-valuetext|data-hint|placeholder|alt|label|value)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))/gid;
    for (const m of source.matchAll(markup)) {
      if (m[1]?.toLowerCase() === 'script') javascript(m[2], m.indices[2][0]);
      else if (m[1] || m[0].startsWith('<!--')) continue;
      else if (m[0].startsWith('<')) {
        for (const a of m[0].matchAll(attrs)) {
          // 表单值只在按钮上作为标签显示。其他 value 是数据或实际指令。
          if (a[1].toLowerCase() === 'value' && !/^<input\b[^>]*\btype=["']?(?:button|submit|reset)\b/i.test(m[0])) continue;
          const group = [2,3,4].find(i => a[i] !== undefined);
          check(a[group], m.index + a.indices[group][0]);
        }
      } else check(m[0], m.index);
    }
  }
  return problems;
}

test('界面文案守卫区分文字、可访问属性、代码与坐标', () => {
  assert.deepEqual(scan('a.html', '<!-- 游戏服 --><p data-id="实例">已停服</p>'), []);
  assert.equal(scan('a.html', '<p title="操作!" aria-label="您">选实例</p><script>hint="恢复点"</script>').length, 4);
  assert.deepEqual(scan('world.js', "// '实例'\nconst s = ' · 中心 (' + x;"), []);
  assert.equal(scan('a.js', "const value = ok ? '玩家,请稍候' : `游戏服`;").length, 2);
});

test('web 下的页面和脚本文案使用定稿术语和中文标点', () => {
  const problems = [];
  for (const name of fs.readdirSync(root, {recursive:true}).sort()) {
    if (/\.(?:html|js)$/.test(name)) problems.push(...scan(name, fs.readFileSync(path.join(root, name), 'utf8')));
  }
  assert.deepEqual(problems, []);
});
