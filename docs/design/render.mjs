// Renders a design-canvas source (*.dc.html) into a static preview.
// Usage: node docs/design/render.mjs <src.dc.html> <out.html> [stateJSON] [propsJSON]
// Example ("comeu algo diferente" open):
//   node docs/design/render.mjs docs/design/mockups/src/B-avaliar.dc.html \
//     docs/design/mockups/B-avaliar-diferente.html '{"different":true}'
// No dependencies: Node 18+ only.
import fs from 'node:fs';
import path from 'node:path';

const [src, out, stateArg, propsArg] = process.argv.slice(2);
const text = fs.readFileSync(src, 'utf8');

const title = (text.match(/<title>([\s\S]*?)<\/title>/) || [])[1] || '';
const lang = (text.match(/<html lang="([^"]+)"/) || [])[1] || 'pt-BR';
const helmet = (text.match(/<helmet>\n?([\s\S]*?)<\/helmet>/) || [])[1] || '';
const body = (text.match(/<x-dc>\n?<helmet>[\s\S]*?<\/helmet>\n?([\s\S]*?)<\/x-dc>/) || [])[1];
const scriptM = text.match(/<script type="text\/x-dc" data-dc-script data-props='([^']*)'>([\s\S]*?)<\/script>/);
const propsDef = JSON.parse(scriptM[1]);
const code = scriptM[2];

class DCLogic {
  constructor() { this.state = {}; }
  setState() {}
}
const Component = new Function('DCLogic', code + '\nreturn Component;')(DCLogic);
const comp = new Component();
const props = {};
for (const [k, v] of Object.entries(propsDef)) if (!k.startsWith('$') && 'default' in v) props[k] = v.default;
Object.assign(props, propsArg ? JSON.parse(propsArg) : {});
comp.props = props;
if (stateArg) Object.assign(comp.state, JSON.parse(stateArg));
const vals = comp.renderVals();

const get = (scope, expr) => {
  expr = expr.trim();
  if (expr === 'true') return true;
  if (expr === 'false') return false;
  return expr.split('.').reduce((o, k) => (o == null ? undefined : o[k]), scope);
};
const str = (v) => (v == null ? '' : typeof v === 'function' ? '' : String(v));

// Find the matching close tag for a block element, honouring nesting.
function block(tpl, tag, start) {
  const re = new RegExp(`<${tag}\\b|</${tag}>`, 'g');
  re.lastIndex = start + 1;
  let depth = 1, m;
  while ((m = re.exec(tpl))) {
    depth += m[0].startsWith('</') ? -1 : 1;
    if (depth === 0) return { inner: tpl.slice(tpl.indexOf('>', start) + 1, m.index), end: m.index + m[0].length };
  }
  throw new Error('unclosed ' + tag);
}

function render(tpl, scope) {
  let outS = '', i = 0;
  const open = /<(sc-for|sc-if)\b([^>]*)>/g;
  let m;
  while ((m = open.exec(tpl))) {
    outS += interp(tpl.slice(i, m.index), scope);
    const { inner, end } = block(tpl, m[1], m.index);
    const attrs = Object.fromEntries([...m[2].matchAll(/([\w-]+)="([^"]*)"/g)].map((a) => [a[1], a[2]]));
    const expr = (s) => s.replace(/^\{\{|\}\}$/g, '');
    if (m[1] === 'sc-for') {
      for (const item of get(scope, expr(attrs.list)) || []) outS += render(inner, { ...scope, [attrs.as]: item });
    } else if (get(scope, expr(attrs.value))) {
      outS += render(inner, scope);
    }
    i = open.lastIndex = end;
  }
  return outS + interp(tpl.slice(i), scope);
}

function interp(s, scope) {
  // Event handlers do not exist in the static preview.
  s = s.replace(/\s+on[A-Z]\w*="\{\{[^}]*\}\}"/g, '');
  // Links between boards point at the generated previews.
  s = s.replace(/href="([\w-]+)\.dc\.html"/g, 'href="$1.html"');
  return s.replace(/\{\{([^}]*)\}\}/g, (_, e) => str(get(scope, e)));
}

const paletteNote = props.palette ? ` (paleta: ${props.palette}${props.theme ? `, tema: ${props.theme}` : ''})` : props.theme ? ` (tema: ${props.theme})` : '';
const bg = vals.previewBg || '#E9E2E6';
const html = `<!doctype html>
<html lang="${lang}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>${title}</title>
<!-- Gerado a partir de src/${path.basename(src)}${paletteNote}. Prévia estática: sem interação. -->
${helmet}<style>body{background:${bg}}body>div{margin:0 auto}</style>
</head>
<body>
${render(body, vals)}</body>
</html>
`;
fs.writeFileSync(out, html);
