import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHmac } from 'node:crypto';
import { verifyWebhook, PaymentHub } from './index.ts';

test('webhook signs exact body and rejects stale or altered messages', async () => {
  const now = Date.now();
  const timestamp = String(Math.floor(now / 1000));
  const body = JSON.stringify({ id: 'evt_a', type: 'payment.succeeded', version: '2026-01' });
  const signature = createHmac('sha256', 'secret')
    .update(`v1\nevt_a\n${timestamp}\n${body}\n`)
    .digest('hex');
  const headers = new Headers({
    'Payment-Hub-Event-ID': 'evt_a',
    'Payment-Hub-Timestamp': timestamp,
    'Payment-Hub-Signature': `v1=${signature}`,
    'Payment-Hub-Version': 'v1',
  });
  assert.equal((await verifyWebhook('secret', headers, body, now)).id, 'evt_a');
  await assert.rejects(verifyWebhook('secret', headers, '{}', now));
  await assert.rejects(verifyWebhook('secret', headers, body, now + 360_000));
});

test('rejects fractional amounts and unsafe endpoint URLs before making requests', () => {
  const client = new PaymentHub('http://127.0.0.1:8080', 'secret');
  assert.throws(() =>
    client.createIntent('order-key-123', {
      merchant_id: 'm',
      business_order_no: 'b',
      amount: 0.5,
      currency: 'CNY',
      description: 'test',
    }),
  );
  assert.throws(() => new PaymentHub('https://user:password@example.com', 'secret'));
});
