import assert from 'node:assert/strict';
import test from 'node:test';
import { downloadByBlob, getDownloadFileName } from '../src/utils/downloadFile';

test('download filenames preserve encoded Chinese names without path segments', () => {
  assert.equal(getDownloadFileName('attachment; filename=%E8%AE%A2%E5%8D%95+export.xlsx'), '订单 export.xlsx');
  assert.equal(getDownloadFileName("attachment; filename*=UTF-8''%E8%AE%A2%E5%8D%95%2Bexport.xlsx"), '订单+export.xlsx');
  assert.equal(getDownloadFileName('attachment; filename="reports/export.xlsx"'), 'export.xlsx');
  assert.equal(getDownloadFileName('attachment; filename="reports\\export.xlsx"'), 'export.xlsx');
  assert.equal(getDownloadFileName('attachment; filename=%invalid'), 'export.xlsx');
  assert.equal(getDownloadFileName('attachment; filename=..'), 'export.xlsx');
  assert.equal(getDownloadFileName(''), 'export.xlsx');
});

test('authenticated download uses a temporary blob link and releases it', (t) => {
  const events: string[] = [];
  const blob = new Blob(['local-test-data']);
  const link = {
    href: '',
    download: '',
    click: () => events.push('click'),
    remove: () => events.push('remove'),
  };
  t.mock.method(URL, 'createObjectURL', (value: Blob) => {
    assert.equal(value, blob);
    return 'blob:local-download';
  });
  t.mock.method(URL, 'revokeObjectURL', (value: string) => {
    assert.equal(value, 'blob:local-download');
    events.push('revoke');
  });
  let cleanup: (() => void) | undefined;
  t.mock.method(globalThis, 'setTimeout', ((fn: () => void) => {
    cleanup = fn;
    return 1;
  }) as unknown as typeof setTimeout);
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'document');
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      createElement: (tag: string) => {
        assert.equal(tag, 'a');
        return link;
      },
      body: { appendChild: () => events.push('append') },
    },
  });
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, 'document', previous);
    else Reflect.deleteProperty(globalThis, 'document');
  });
  downloadByBlob(blob, 'report.xlsx');
  assert.equal(link.href, 'blob:local-download');
  assert.equal(link.download, 'report.xlsx');
  assert.deepEqual(events, ['append', 'click', 'remove']);
  assert.ok(cleanup);
  cleanup();
  assert.deepEqual(events, ['append', 'click', 'remove', 'revoke']);
});
