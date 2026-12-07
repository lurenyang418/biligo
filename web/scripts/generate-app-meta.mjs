import fs from 'node:fs/promises';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));

async function main() {
	const webDir = path.resolve(__dirname, '..');
	const outDir = path.join(webDir, 'src', 'lib', 'generated');
	const versionFile = path.join(outDir, 'app-version.ts');
	const version = process.env.BILIGO_VERSION?.trim() || 'dev';

	await fs.mkdir(outDir, { recursive: true });
	const banner = `// 该文件由 web/scripts/generate-app-meta.mjs 自动生成，请勿手动编辑。\n`;

	await fs.writeFile(
		versionFile,
		`${banner}export const APP_VERSION = ${JSON.stringify(version)};\n`,
		'utf8'
	);

	console.log(`[generate-app-meta] APP_VERSION=${version}`);
}

main().catch((err) => {
	console.error(`[generate-app-meta] 生成失败: ${err?.stack || err}`);
	process.exit(1);
});
