// A deliberately small bundler. A StreamElements custom widget takes one JS blob with no module
// loader, while the source stays as plain ES modules so node can test it directly. Supported
// syntax is the subset the source uses: relative named imports and `export function|const|class`
// declarations. `export let` is refused because importers would get a copy, not a live binding.
// Anything else fails loudly instead of producing a broken widget.
import { readFileSync } from 'node:fs';
import { dirname, relative, resolve } from 'node:path';

const IMPORT = /^import\s*\{([^}]*)\}\s*from\s*['"]([^'"]+)['"];?[ \t]*$/gm;
const EXPORT_DECL =
  /^export\s+(?:async\s+)?(function\*?|const|class)\s+([A-Za-z_$][\w$]*)/gm;

export function parseModule(source, file) {
  const imports = [];
  let body = source.replace(IMPORT, (_, names, spec) => {
    if (!spec.startsWith('.'))
      throw new Error(`${file}: only relative imports are bundled (${spec})`);
    imports.push({
      names: names
        .split(',')
        .map((n) => n.trim())
        .filter(Boolean),
      spec,
    });
    return '';
  });
  const exportsList = [];
  body = body.replace(EXPORT_DECL, (match, kind, name) => {
    exportsList.push(name);
    return match.replace(/^export\s+/, '');
  });
  const leftover = /^\s*(import|export)\b/m.exec(body);
  if (leftover) {
    const line = body.slice(leftover.index).split('\n')[0].trim();
    throw new Error(`${file}: unsupported module syntax: ${line}`);
  }
  for (const { names } of imports) {
    const bad = names.find((n) => /\s/.test(n));
    if (bad)
      throw new Error(`${file}: renamed imports are not supported (${bad})`);
  }
  return { imports, exports: exportsList, body };
}

// Returns one IIFE. Modules run in dependency order, each in its own function scope.
export function bundle(entry) {
  const root = dirname(resolve(entry));
  const modules = new Map();
  const order = [];
  const visiting = new Set();

  function visit(file) {
    if (modules.has(file)) return;
    if (visiting.has(file))
      throw new Error(`import cycle at ${relative(root, file)}`);
    visiting.add(file);
    const parsed = parseModule(
      readFileSync(file, 'utf8'),
      relative(root, file),
    );
    parsed.deps = parsed.imports.map((imp) => ({
      ...imp,
      file: resolve(dirname(file), imp.spec),
    }));
    for (const dep of parsed.deps) visit(dep.file);
    visiting.delete(file);
    modules.set(file, parsed);
    order.push(file);
  }
  visit(resolve(entry));

  const id = (file) => JSON.stringify(relative(root, file));
  const parts = order.map((file) => {
    const m = modules.get(file);
    const imports = m.deps
      .map((d) => {
        const missing = d.names.filter(
          (n) => !modules.get(d.file).exports.includes(n),
        );
        if (missing.length) {
          throw new Error(
            `${relative(root, file)}: ${relative(root, d.file)} does not export ${missing.join(', ')}`,
          );
        }
        return `const { ${d.names.join(', ')} } = __m[${id(d.file)}];\n`;
      })
      .join('');
    return `__m[${id(file)}] = (() => {\n${imports}${m.body.trim()}\nreturn { ${m.exports.join(', ')} };\n})();`;
  });
  return `(() => {\n'use strict';\nconst __m = {};\n${parts.join('\n\n')}\n})();\n`;
}
