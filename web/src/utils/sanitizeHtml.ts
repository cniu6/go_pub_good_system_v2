import DOMPurify from 'dompurify';

/**
 * 使用 DOMPurify 对 HTML 内容进行消毒，防止存储型 XSS。
 * 用于 v-html 渲染服务端返回的富文本、消息内容等不可信数据。
 */
export function sanitizeHtml(html: string | null | undefined): string {
  return DOMPurify.sanitize(html ?? '');
}
