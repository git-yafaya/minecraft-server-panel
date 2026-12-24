'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const nativeTypes = new Set(['time', 'date', 'datetime-local', 'color', 'range']);
const sizes = new Set(['11px', '12px', '13px', '14px', '16px', '22px', '28px']);
const weights = new Set(['400', '500', '600']);
const namedColors = new Set(`aliceblue antiquewhite aqua aquamarine azure beige bisque black blanchedalmond blue
  blueviolet brown burlywood cadetblue chartreuse chocolate coral cornflowerblue cornsilk crimson cyan
  darkblue darkcyan darkgoldenrod darkgray darkgreen darkgrey darkkhaki darkmagenta darkolivegreen darkorange
  darkorchid darkred darksalmon darkseagreen darkslateblue darkslategray darkslategrey darkturquoise darkviolet
  deeppink deepskyblue dimgray dimgrey dodgerblue firebrick floralwhite forestgreen fuchsia gainsboro ghostwhite
  gold goldenrod gray green greenyellow grey honeydew hotpink indianred indigo ivory khaki lavender lavenderblush
  lawngreen lemonchiffon lightblue lightcoral lightcyan lightgoldenrodyellow lightgray lightgreen lightgrey
  lightpink lightsalmon lightseagreen lightskyblue lightslategray lightslategrey lightsteelblue lightyellow lime
  limegreen linen magenta maroon mediumaquamarine mediumblue mediumorchid mediumpurple mediumseagreen mediumslateblue
  mediumspringgreen mediumturquoise mediumvioletred midnightblue mintcream mistyrose moccasin navajowhite navy
  oldlace olive olivedrab orange orangered orchid palegoldenrod palegreen paleturquoise palevioletred papayawhip
  peachpuff peru pink plum powderblue purple rebeccapurple red rosybrown royalblue saddlebrown salmon sandybrown
  seagreen seashell sienna silver skyblue slateblue slategray slategrey snow springgreen steelblue tan teal thistle
  tomato turquoise violet wheat white whitesmoke yellow yellowgreen accentcolor accentcolortext activetext
  buttonborder buttonface buttontext canvas canvastext field fieldtext graytext highlight highlighttext linktext
  mark marktext selecteditem selecteditemtext visitedtext`.split(/\s+/));

// 全站权限、绑定和 hidden 状态须压过后加载的布局规则（包括 ID 选择器）。
const hiddenRule = '[hidden],[data-unavailable],html[data-binding=pending] [data-capability],html[data-session=loading] .sidebar';
const cssStrings = /"(?:\\[\s\S]|[^"\\])*"|'(?:\\[\s\S]|[^'\\])*'/g;
const jsStrings = /"(?:\\[\s\S]|[^"\\\n])*"|'(?:\\[\s\S]|[^'\\\n])*'|`(?:\\[\s\S]|[^`\\])*`/g;
const blank = text => text.replace(/[^\n]/g, ' ');
const colorProperty = /^(?:--|(?:background|border|outline|column-rule|text-decoration|text-emphasis)(?:-|$)|[\w-]*color$|(?:box|text)-shadow$|(?:fill|stroke|filter)$)/i;
const presentation = /^(?:fill|stroke|color|bgcolor|bordercolor|stop-color|flood-color|lighting-color|font-size|font-weight)$/i;

function selectors(text) {
  const list = [];
  let start = 0, depth = 0;
  for (const m of text.replace(cssStrings, blank).matchAll(/[()[\],]/g)) {
    if (m[0] === '(' || m[0] === '[') depth++;
    if (m[0] === ')' || m[0] === ']') depth--;
    if (!depth && m[0] === ',') {
      list.push(text.slice(start, m.index).trim());
      start = m.index + 1;
    }
  }
  return [...list, text.slice(start).trim()];
}

function scan(files) {
  const problems = [], declarations = [], tokens = new Map();
  function fail(file, at, rule, detail) {
    const line = file.text.slice(0, at).split('\n').length;
    problems.push(`${file.name}:${line} [${rule}] ${detail}`);
  }
  function declare(file, at, property, value, selector = '', scope = '') {
    if (!property.startsWith('--')) property = property.toLowerCase();
    declarations.push({file, at, property, value, selector, scope});
    if (property.startsWith('--')) {
      if (!tokens.has(property)) tokens.set(property, []);
      tokens.get(property).push(value);
    }
  }
  function colors(file, at, value, checkNames) {
    const code = value.replace(/url\(\s*(?:"[^"]*"|'[^']*'|[^)]*)\s*\)/gi, blank).replace(cssStrings, blank);
    for (const m of code.matchAll(/\bcolor-mix\s*\(([^,)]*)/gi)) {
      if (!/^in\s+oklab$/i.test(m[1].trim())) fail(file, at + m.index, 'color-mix', '混色空间必须为 in oklab');
    }
    if (file.name === 'web/theme.css') return;
    const literals = /#(?:[\da-f]{8}|[\da-f]{6}|[\da-f]{4}|[\da-f]{3})(?![\w-])|(?<![\w-])(?:rgba?|hsla?|hwb|(?:ok)?(?:lab|lch)|color|device-cmyk|light-dark|contrast-color)\s*\(/gi;
    for (const m of code.matchAll(literals)) fail(file, at + m.index, '颜色字面量', `${m[0]} 应取自 web/theme.css 的令牌`);
    if (checkNames) for (const m of code.matchAll(/[\w-]+/g)) {
      if (namedColors.has(m[0].toLowerCase())) fail(file, at + m.index, '颜色字面量', `${m[0]} 应取自 web/theme.css 的令牌`);
    }
  }
  function css(file, text, offset, inlineSelector = '') {
    const code = text.replace(new RegExp(cssStrings.source + '|/\\*[\\s\\S]*?\\*/', 'g'), s => s.startsWith('/*') ? blank(s) : s);
    const delimiters = code.replace(cssStrings, blank).replace(/url\([^)]*\)/gi, blank);
    const stack = [inlineSelector];
    let begin = 0, depth = 0;
    for (const m of (delimiters + ';').matchAll(/[;{}()]/g)) {
      if (m[0] === '(') { depth++; continue; }
      if (m[0] === ')') { depth--; continue; }
      if (depth > 0) continue;
      const part = code.slice(begin, m.index);
      if (m[0] === '{') stack.push(part.trim());
      else {
        const d = /^\s*([\w-]+)\s*:\s*([\s\S]*?)\s*$/d.exec(part);
        if (d) declare(file, offset + begin + d.indices[2][0], d[1], d[2], stack.at(-1), stack.slice(0, -1).join('{'));
        if (m[0] === '}') stack.pop();
      }
      begin = m.index + 1;
    }
  }
  function html(file, text, offset) {
    const code = text.replace(/<!--[\s\S]*?-->/g, blank);
    const tags = /<([a-z][\w:-]*)(?=\s|\/?>)(?:"[^"]*"|'[^']*'|[^'"<>])*>/gi;
    let tag;
    while ((tag = tags.exec(code))) {
      const name = tag[1].toLowerCase(), attrs = new Map();
      const attributes = /([^\s"'=<>/]+)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>`]+)))?/dg;
      attributes.lastIndex = name.length + 1;
      for (const m of tag[0].matchAll(attributes)) {
        const group = [2,3,4].find(i => m[i] !== undefined);
        attrs.set(m[1].toLowerCase(), {value: m[group] || '', at: offset + tag.index + (m.indices[group]?.[0] ?? m.index)});
      }
      const attr = key => attrs.get(key)?.value || '';
      const selector = name + (attr('id') && '#' + attr('id')) + (attr('class') && '.' + attr('class').trim().split(/\s+/).join('.'));
      if (name === 'select' || (name === 'input' && nativeTypes.has(attr('type').toLowerCase()))) {
        fail(file, attrs.get('type')?.at ?? offset + tag.index, '原生控件', name === 'select' ? '<select>' : 'input type=' + attr('type'));
      }
      for (const [key, {at,value}] of attrs) {
        if (key === 'style') css(file, value, at, selector);
        if (/^on[a-z]+$/.test(key)) js(file, value, at);
        if (presentation.test(key) || (name === 'meta' && attr('name') === 'theme-color' && key === 'content')) {
          declare(file, at, key === 'content' ? 'color' : key, value, selector);
        }
      }
      if ((attr('role').toLowerCase().split(/\s+/).includes('status') || attrs.has('aria-live')) &&
          !/^(?:area|base|br|col|embed|hr|img|input|link|meta|param|source|track|wbr)$/.test(name) &&
          !new RegExp('^\\s*</' + name + '\\s*>', 'i').test(code.slice(tags.lastIndex))) {
        fail(file, offset + tag.index, '动态播报区', `${selector} 的 HTML 初始内容必须为空`);
      }
      if (name === 'style' || name === 'script') {
        const close = new RegExp('</' + name + '\\s*>', 'ig');
        close.lastIndex = tags.lastIndex;
        const end = close.exec(code), body = code.slice(tags.lastIndex, end?.index);
        (name === 'style' ? css : js)(file, body, offset + tags.lastIndex);
        tags.lastIndex = end ? close.lastIndex : code.length;
      }
    }
  }
  function js(file, text, offset) {
    // 跳过注释和常见正则字面量，同时保留字符串里的 https:// 和 HTML。
    const comments = /\/\/[^\n]*|\/\*[\s\S]*?\*\/|(?<=[(:,=!?&|]\s*|\breturn\s+)\/(?:\\.|\[(?:\\.|[^\]\\\n])*\]|[^/\\[\n])+\/[a-z]*/;
    const code = text.replace(new RegExp(jsStrings.source + '|' + comments.source, 'g'), s => s[0] === '/' ? blank(s) : s);
    const syntax = code.replace(jsStrings, blank);
    for (const m of code.matchAll(jsStrings)) {
      // HTML 字符串的转义引号要还原；逐行补齐长度，诊断仍能指向原文件行号。
      let value = m[0].slice(1, -1);
      if (value.includes('\\')) value = value.split('\n').map(line => line.replace(/\\(["'`/\\])/g, '$1').padEnd(line.length)).join('\n');
      const at = offset + m.index + 1;
      const start = syntax.lastIndexOf(';', m.index) + 1;
      const before = code.slice(start, m.index);
      const setter = /\b(?:setAttribute|setProperty)\s*\(\s*['"`]([\w:-]+)['"`]\s*,\s*$/.exec(before);
      const assignment = /(?:\b|['"`])([\w-]+)['"`]?\]?\s*[:=]\s*$/.exec(before);
      const property = (setter?.[1] || assignment?.[1] || '').replace(/[A-Z]/g, c => '-' + c.toLowerCase());
      const nativeProperty = /(?:\.type|\[\s*['"`]type['"`]\s*\])\s*=(?!=)\s*(?:[^{};,]*[?:]\s*)?$/.test(before) ||
        (property === 'type' && (setter || /\bObject\.assign\([^;]*\{[^}]*$/.test(before)));
      if ((value.toLowerCase() === 'select' && /\b(?:createElement|make)\s*\(\s*(?:[^(),;]*[?:]\s*)?$/.test(before)) ||
          (nativeProperty && nativeTypes.has(value.toLowerCase()))) {
        fail(file, at, '原生控件', value);
      }
      if (value.toLowerCase() === 'important' && /\.setProperty\s*\([^;()]*,\s*$/.test(syntax.slice(start, m.index))) {
        fail(file, at, '!important', '脚本设置了 important 优先级');
      }
      if (/<[a-z][\w:-]*(?=\s|\/?>)/i.test(value)) { html(file, value, at); continue; }
      if (/(?:\b(?:querySelector(?:All)?|closest|matches|getElementById|byId|el|location\.(?:assign|replace))|\$\$?)\s*\(\s*$/.test(before) ||
          /(?:^|[-:])(?:id|href|hash|selector|fragment|location)$/.test(property) ||
          /\b(?:hash|href|id|selector|fragment)\s*(?:===?|!==?)\s*$/.test(before) ||
          /^(?:https?:\/\/|\.{0,2}\/|[\w-]+\.)[^{}\s]*#[\w-]+$/i.test(value)) continue;
      if (property === 'css-text' || property === 'style' || /^[\w-]+\s*:(?!\/\/)/.test(value)) {
        css(file, value, at, '<inline>');
      } else if (/[^$]\{[^}]*:[^}]*\}/.test(value)) css(file, value, at);
      else if (/^(?:font|font-size|font-weight|outline|fill-style|stroke-style)$/.test(property) || /^(?:animation|transition)(?:-|$)/.test(property) || colorProperty.test(property)) {
        declare(file, at, property.replace(/^(fill|stroke)-style$/, '$1'), value);
      } else colors(file, at, value, false);
    }
    for (const m of syntax.matchAll(/\b(fontWeight|fontSize|outline)\s*[:=]\s*(\d+(?:\.\d+)?)(?![.\w])/dg)) {
      declare(file, offset + m.indices[2][0], m[1].replace(/[A-Z]/g, c => '-' + c.toLowerCase()), m[2]);
    }
  }
  for (const file of files) {
    ({'.css':css, '.html':html, '.js':js})[path.extname(file.name)](file, file.text, 0);
  }
  function tokenValues(value, seen = []) {
    const token = /^var\(\s*(--[\w-]+)\s*(?:,\s*((?:[^()]|\((?:[^()]|\([^()]*\))*\))+))?\)$/.exec(value);
    if (!token || seen.includes(token[1])) return [value];
    const values = [...(tokens.get(token[1]) || [])];
    if (token[2]) values.push(token[2].trim());
    return values.length ? values.flatMap(v => tokenValues(v, [...seen, token[1]])) : [value];
  }
  const motionProperty = /^(?:transition|animation)(?:-|$)/;
  const gated = selector => /^(?:html|:root)?\[data-motion\](?=$|[\s>:.#\[])/i.test(selector);
  function motionMedia(scope, preference) {
    return scope.split('{').some(rule => /^@media\b/i.test(rule) && selectors(rule.slice(6)).every(query => !/\bor\b/i.test(query) &&
      new RegExp('(?:^|\\band\\s*)\\(\\s*prefers-reduced-motion\\s*:\\s*' + preference + '\\s*\\)','i').test(query)));
  }
  const reduced = declarations.filter(d => motionMedia(d.scope,'reduce') && d.value === 'none' &&
    selectors(d.selector).some(s => /^\[data-motion\]\s+\*$/.test(s)));
  const reducedOff = ['animation','transition'].every(prop => reduced.some(d => d.property === prop));
  // 逐个展开动效令牌，时长换算后用同一上限检查，兼顾逗号分隔的多个过渡。
  function motionValues(value, seen = []) {
    const ref = /var\(\s*(--[\w-]+)(?:\s*,\s*([^()]*))?\s*\)/.exec(value);
    if (!ref) return [value];
    const values = seen.includes(ref[1]) ? [] : [...(tokens.get(ref[1]) || [])];
    if (ref[2]) values.push(ref[2]);
    return (values.length ? values : ['?']).flatMap(replacement =>
      motionValues(value.replaceAll(ref[0],replacement), [...seen,ref[1]]));
  }
  function checkMotion(d, prop, value) {
    const {file, at, selector, scope} = d;
    if (!selectors(selector).every(gated)) fail(file,at,'动效开关',`${selector} 的 ${prop} 须受 [data-motion] 控制`);
    if (value === 'none') return;
    if (!motionMedia(scope,'no-preference') || !reducedOff) fail(file,at,'减弱动态效果','须限定 no-preference 并在 reduce 下关闭过渡和动画');
    for (const resolved of motionValues(value)) for (const item of selectors(resolved)) {
      if (/^transition(?:-property)?$/.test(prop)) {
        const words = item.replace(/[\w-]+\([^()]*\)/g,'').toLowerCase().split(/\s+/);
        const property = words.some(word => /^[a-z-][\w-]*$/.test(word) && !/^(?:ease(?:-in|-out|-in-out)?|linear|step-start|step-end|allow-discrete|normal)$/.test(word));
        if (words.includes('all') || prop === 'transition' && !property) fail(file,at,'过渡属性','逐项指定需要过渡的属性');
      }
      if (!/^(?:animation|transition)(?:-duration)?$/.test(prop)) continue;
      if (/\?|\b(?:calc|min|max|clamp)\(/i.test(item)) fail(file,at,'动效时长','请指定可核对的时长或时长令牌');
      const time = /(?:^|\s)(-?(?:\d*\.)?\d+)(ms|s)(?=\s|$)/i.exec(item);
      const duration = time && Number(time[1]) * (time[2].toLowerCase() === 's' ? 1000 : 1);
      if (duration <= 300) continue;
      const breathName = prop === 'animation' && /\bstatus-breathe\b/.test(item) || prop === 'animation-duration' && declarations.some(other =>
        other.file === file && other.selector === selector && other.scope === scope && other.property === 'animation-name' && other.value === 'status-breathe');
      const breathing = duration === 1600 && breathName && selectors(selector).every(s => /(?:\.status|\.dot)\b/.test(s) && /\[data-state=(?:starting|restart-pending)\]/.test(s));
      if (!breathing) fail(file,at,'动效时长',`${duration}ms 超过 300ms`);
    }
  }
  const noOutline = /(?:^|\s)(?:none|hidden|transparent|0(?:\.0+)?(?:px)?)(?:\s|$)/i;
  const focusTarget = s => s.replace(/:not\(:focus-visible\)|:focus(?:-visible)?\b/g, '').replace(/\s+/g,' ').trim();
  function focusAlternative(d, target) {
    return declarations.some(other => {
      if (other.file !== d.file || other.scope !== d.scope) return false;
      if (!selectors(other.selector).some(s => /:focus-visible\b/.test(s.replace(/:not\(:focus-visible\)/g, '')) && focusTarget(s) === focusTarget(target))) return false;
      if (other.property === 'outline') return !noOutline.test(other.value) && /\b(?:auto|solid|dashed|dotted|double|groove|ridge|inset|outset)\b/.test(other.value) &&
        (other.at > d.at || !/:focus/.test(target));
      if (other.property === 'box-shadow') return /[1-9][\d.]*[a-z]+/i.test(other.value) && !/\btransparent\b/.test(other.value);
      return /\b(?:input|textarea)\b/.test(target) && /^(?:border|border-color)$/.test(other.property) && !noOutline.test(other.value);
    });
  }
  for (const d of declarations) {
    const {file, at, selector} = d, prop = d.property.toLowerCase(), value = d.value.trim();
    const motion = prop.replace(/^-(?:webkit|moz|ms|o)-/,'');
    if (motionProperty.test(motion)) checkMotion(d, motion, value);
    colors(file, at, value, colorProperty.test(prop));
    const important = /!\s*important\b/i.exec(value.replace(cssStrings, blank));
    if (important && !(file.name === 'web/app.css' && !d.scope && selectors(selector).join(',') === hiddenRule &&
        prop === 'display' && /^none\s*!\s*important$/i.test(value))) fail(file, at + important.index, '!important', `${selector} 的 ${prop}`);
    if (prop === 'outline' && noOutline.test(value)) {
      for (const target of selectors(selector)) {
        // tabindex=-1 的标题和区域只接受脚本聚焦，键盘 Tab 到不了，不需要焦点环。
        if (/\[tabindex=["']?-1["']?\]/.test(target)) continue;
        if (!focusAlternative(d, target)) {
          fail(file, at, '键盘焦点', `${target || '内联样式'} 移除了轮廓，需为同一控件提供 :focus-visible 指示`);
        }
      }
    }
    if (value === 'inherit' || !['font','font-size','font-weight'].includes(prop)) continue;
    const terminal = selectors(selector).every(s => /(?:^|[\s>])(?:[\w-]+)?(?:\.terminal|#lines)(?![\w-])/.test(s.split(/[+~]/).at(-1)));
    for (const resolved of tokenValues(value)) {
      let size = prop === 'font-size' ? resolved : '', weight = prop === 'font-weight' ? resolved : '';
      if (prop === 'font') {
        const parts = resolved.match(/var\((?:[^()]|\([^()]*\))*\)|[^\s/]+/g) || [];
        for (const part of parts) {
          if (/^(?:normal|italic|oblique|small-caps|[\w-]*condensed|[\w-]*expanded)$/.test(part)) continue;
          if (tokenValues(part).every(v => /^(?:\d+|bold|bolder|lighter)$/.test(v))) weight = part;
          else { size = part; break; }
        }
        if (!size) size = resolved;
      }
      if (size && !tokenValues(size).every(v => sizes.has(v) || (v === '12.5px' && terminal))) fail(file, at, 'font-size', `${size} 超出字号阶梯（12.5px 仅用于终端）`);
      if (weight && !tokenValues(weight).every(v => weights.has(v))) fail(file, at, 'font-weight', `${weight} 须为 400、500 或 600`);
    }
  }
  return [...new Set(problems)];
}

function webFiles(dir) {
  return fs.readdirSync(dir, {withFileTypes:true}).flatMap(entry => {
    const file = path.join(dir, entry.name);
    if (entry.isDirectory()) return webFiles(file);
    if (!/\.(?:html|css|js)$/.test(file)) return [];
    return [{name:path.relative(path.join(__dirname,'..'), file).split(path.sep).join('/'), text:fs.readFileSync(file, 'utf8')}];
  });
}

test('web 的页面、组件样式和脚本符合设计规范', () => {
  const issues = scan(webFiles(path.join(__dirname, '..', 'web')));
  assert.equal(issues.length, 0, '\n' + issues.join('\n'));
});

test('守卫允许主题种子、继承、终端字号、片段引用和空播报区', () => {
  const issues = scan([
    {name:'web/theme.css', text:':root { --ink:#abcd; --fg:rgb(1 2 3); --body-size:14px; --weight:500; }'},
    {name:'web/app.css', text:`
      /* font-weight:900; color:#abc; !important */
      ${hiddenRule} { display:none !important; }
      #abc { fill:url(#abc); color:color-mix(in oklab,var(--fg),transparent); content:"red #fff"; }
      .terminal #lines { font:400 12.5px/1.5 monospace; }
      .text { --body:var(--body-size); font:var(--weight, 400) var(--body) sans-serif; }
      [tabindex="-1"]:focus,h1[tabindex=-1]:focus-visible { outline:none; }
      :is(button,:not(.skip)):focus { outline:0; }
      :is(button,:not(.skip)):focus-visible { outline:2px solid var(--ink); }
      :is(input:not([type=radio],[type=checkbox]),textarea):is(:focus,:focus-visible) { outline:none; border-color:var(--ink); }`},
    {name:'web/page.html', text:`<input type="text"><mc-select></mc-select><a href="#abc">页面</a>
      <span role="status"><!-- 保留播报节点 --></span><ul aria-live=polite> </ul>
      <svg><use href="#ace" fill="url(#fff)"></use></svg>`},
    {name:'web/app.js', text:`// node.type='time'; '#aaa'
      const node = document.querySelector('#abc'), other = byId('#deadbeef');
      node.matches('[href="#abc"]'); node.setAttribute('href','#ace'); location.hash = '#abcd';
      if (location.hash === '#cafe') node.setAttribute('xlink:href','#fff');
      const path = '/image.svg#abc', schema = {type:'date'}; const re = /"#[a-f]{3}"/g;
      node.style.color = 'var(--fg)';`},
  ]);
  assert.deepEqual(issues, []);
});

test('动效守卫识别毫秒、秒和令牌，允许受状态限制的呼吸周期', () => {
  const rules = `
    :root { --time:.12s; --ease:cubic-bezier(.2,.7,.2,1); }
    @media (prefers-reduced-motion:no-preference) {
      [data-motion] button,[data-motion] mc-select::part(trigger) { transition:opacity var(--time) var(--ease),color 300ms var(--ease); }
      [data-motion] .dot[data-state=starting] { animation-name:status-breathe; animation-duration:1.6s; }
    }
    @media (prefers-reduced-motion:reduce) { [data-motion] * { transition:none; animation:none; } }`;
  assert.deepEqual(scan([{name:'web/motion.css',text:rules}]),[]);
  assert.ok(scan([{name:'web/motion.css',text:rules.replace('no-preference)','no-preference) or (color)')}]).some(m => m.includes('[减弱动态效果]')));
});

test('每条设计规则定位到违规文件和行，包含内联样式和脚本生成的控件', () => {
  const samples = [
    ...['#abc','#abcd','#abcdef','#12345678','rgb(0 0 0)','hsla(0 10% 10% / .2)','oklch(.4 0 0)','red']
      .map(color => ['x.css', `.a { border:1px solid ${color}; }`, '颜色字面量']),
    ['x.html', '<svg><path fill="#beef"/></svg>', '颜色字面量'],
    ['x.css', '.a {border:1px solid#def}', '颜色字面量'],
    ['x.js', 'box.style.cssText = "color:#fed";', '颜色字面量'],
    ['x.js', 'const paint = "#abcdef";', '颜色字面量'],
    ['theme.css', ':root { --surface:color-mix(in srgb,var(--bg),transparent); }', 'color-mix'],
    ['x.js', 'sheet.replaceSync(".title {font-size: 18px}");', 'font-size'],
    ['x.css', ':root { --size:17px; } h1 {font-size:var(--size)}', 'font-size'],
    ['x.css', '#lines,.card {font-size:12.5px}', 'font-size'],
    ['x.css', ':root { --weight:700; } b {font:var(--weight) 14px sans-serif}', 'font-weight'],
    ['x.js', 'node.style.fontWeight = 700;', 'font-weight'],
    ['x.html', '<select multiple></select>', '原生控件'],
    ...[...nativeTypes].map(type => ['x.html', `<INPUT TYPE='${type}'>`, '原生控件']),
    ['x.js', "el.setAttribute('type', 'date');", '原生控件'],
    ['x.js', "document.createElement('select');", '原生控件'],
    ['x.js', "make('select');", '原生控件'],
    ['x.js', "Object.assign(input, {type:'range'});", '原生控件'],
    ['x.js', "field.type = editable ? 'text' : 'range';", '原生控件'],
    ['x.html', '<button onclick="field.type=\'color\'">设置</button>', '原生控件'],
    ['x.html', "<script>input.type='time';</script>", '原生控件'],
    ['x.js', String.raw`host.innerHTML = "<input type=\"date\">";`, '原生控件'],
    ['x.css', '[data-motion] a {transition:opacity .2s, all 120ms}', '过渡属性'],
    ['x.css', '[data-motion] a {transition:120ms ease-out}', '过渡属性'],
    ['x.css', '[data-motion] a {-webkit-transition:all .12s}', '过渡属性'],
    ['x.css', '[data-motion] a {transition:opacity calc(200ms * 3)}', '动效时长'],
    ['x.css', 'button,[data-motion] a {transition:opacity 160ms}', '动效开关'],
    ['x.css', ':not([data-motion]) button {animation:fade .1s}', '动效开关'],
    ['x.html', '<style>.row {transition-property:opacity}</style>', '动效开关'],
    ['x.js', "el.style.transition = 'opacity .12s'", '动效开关'],
    ['x.css', '[data-motion] a {animation:fade 1s}', '动效时长'],
    ['x.css', '[data-motion] a {animation:status-breathe 1.6s infinite}', '动效时长'],
    ['x.css', ':root {--slow:301ms} [data-motion] a {transition-duration:100ms,var(--slow)}', '动效时长'],
    ['x.css', '@media (prefers-reduced-motion:no-preference) { [data-motion] a {transition:opacity .2s} }', '减弱动态效果'],
    ['x.css', 'a:focus,button:focus {outline:none} a:focus-visible {outline:2px solid var(--ink)}', '键盘焦点'],
    ['x.css', 'a:focus {outline:0} @media print {a:focus-visible {outline:2px solid var(--ink)}}', '键盘焦点'],
    ['x.css', 'a:focus {outline:0} a:not(:focus-visible) {outline:2px solid var(--ink)}', '键盘焦点'],
    ['x.css', 'input:focus-visible {outline:none;border-color:transparent}', '键盘焦点'],
    ['app.css', `${hiddenRule} {opacity:0!important}`, '!important'],
    ['x.html', '<style>.a {display:none! important}</style>', '!important'],
    ['x.js', 'el.style.setProperty("color","var(--fg)","important")', '!important'],
    ['x.js', 'const style = "display:none!important";', '!important'],
    ['x.html', '<div role=status>加载中</div>', '动态播报区'],
    ['x.html', '<div aria-live="polite"><span></span></div>', '动态播报区'],
  ];
  for (const [basename, sample, rule] of samples) {
    const name = 'web/' + basename;
    const issues = scan([{name, text:'\n' + sample}]);
    assert.ok(issues.some(msg => msg.startsWith(`${name}:2 [${rule}]`)), `${sample}\n${issues.join('\n')}`);
  }
  const multiline = scan([{name:'web/nested.html', text:'<style>\n.x {\n color:\n rgb(0,0,0)\n}\n</style>'}]);
  assert.match(multiline[0], /^web\/nested\.html:4 \[颜色字面量\]/);
});
