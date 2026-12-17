const fs = require('fs');
const path = require('path');
const vm = require('vm');
let checkEsmSyntax = null;
try {
  ({ checkEsmSyntax } = require('../scripts/lib/js_bundle'));
} catch {
  checkEsmSyntax = null;
}

const PUBLIC_JS_PREFIX = path.join(process.cwd(), 'public', 'js') + path.sep;
let fileCount = 0;
let errorCount = 0;

function checkJsFiles(dir) {
  const entries = fs.readdirSync(dir, { withFileTypes: true });
  for (const entry of entries) {
    const fullPath = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      if (entry.name !== 'node_modules' && entry.name !== '.agents' && entry.name !== '.git' && entry.name !== '.direnv') {
        checkJsFiles(fullPath);
      }
    } else if (entry.name.endsWith('.js')) {
      fileCount++;
      const code = fs.readFileSync(fullPath, 'utf8');
      try {
        if (checkEsmSyntax && fullPath.startsWith(PUBLIC_JS_PREFIX)) {
          checkEsmSyntax(code, fullPath);
        } else {
          new vm.Script(code, { filename: fullPath });
        }
        console.log('✓ Syntax OK:', path.relative(process.cwd(), fullPath));
      } catch (err) {
        console.error('✗ Syntax Error in', fullPath, ':', err.message);
        errorCount++;
      }
    }
  }
}

checkJsFiles(process.cwd());
console.log(`\nSyntax Check Summary: ${fileCount} files scanned, ${errorCount} errors.`);
if (errorCount > 0) process.exit(1);
