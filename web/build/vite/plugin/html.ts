import type { Plugin } from 'vite';
import { escape } from 'lodash-es';
import pkg from '../../../package.json';
import { GLOB_CONFIG_FILE_NAME } from '../../constant';

// Vite 自身即可注入标题和运行时配置，不需要额外的 HTML 解析器或 EJS。
export function configHtmlPlugin(env: ViteEnv, isBuild: boolean) {
  const base = env.VITE_PUBLIC_PATH.replace(/\/?$/, '/');
  const configSrc = `${base}${GLOB_CONFIG_FILE_NAME}?v=${pkg.version}-${Date.now()}`;
  return {
    name: 'hotgo-html-config',
    transformIndexHtml(html: string) {
      return {
        html: html.replace('__HOTGO_PAGE_TITLE__', () => escape(env.VITE_GLOB_APP_TITLE)),
        tags: isBuild ? [{ tag: 'script', attrs: { src: configSrc }, injectTo: 'head' as const }] : [],
      };
    },
  } satisfies Plugin;
}
