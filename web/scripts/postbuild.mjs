// The static adapter empties the output directory. The Go build embeds that
// directory, so the placeholder that keeps it in version control is restored.
import { writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const dist = resolve(dirname(fileURLToPath(import.meta.url)), '../../internal/webui/dist');
writeFileSync(resolve(dist, '.gitkeep'), '');
