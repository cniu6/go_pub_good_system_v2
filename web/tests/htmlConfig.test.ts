import assert from 'node:assert/strict';
import test from 'node:test';
import { configHtmlPlugin } from '../build/vite/plugin/html';

const html = '<head><title>__HOTGO_PAGE_TITLE__</title></head>';

test('development title is text and does not request a production config', () => {
  const plugin = configHtmlPlugin({ VITE_GLOB_APP_TITLE: 'A & B <测试> $&', VITE_PUBLIC_PATH: '/' } as ViteEnv, false);
  const result = plugin.transformIndexHtml(html);
  assert.equal(result.html, '<head><title>A &amp; B &lt;测试&gt; $&amp;</title></head>');
  assert.deepEqual(result.tags, []);
});

test('production injects one classic configuration script below the deployed base', () => {
  for (const base of ['/panel/nested', '/panel/nested/']) {
    const plugin = configHtmlPlugin({ VITE_GLOB_APP_TITLE: 'HotGo', VITE_PUBLIC_PATH: base } as ViteEnv, true);
    const result = plugin.transformIndexHtml(html);
    assert.equal(result.tags.length, 1);
    const [tag] = result.tags;
    assert.equal(tag.tag, 'script');
    assert.equal(tag.injectTo, 'head');
    assert.match(tag.attrs.src, /^\/panel\/nested\/app\.config\.js\?v=.+-\d+$/);
  }
});
