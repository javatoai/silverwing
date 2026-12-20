'use strict';

const path = require('node:path');
const { createRequire } = require('node:module');

const origin = 'https://api.deepseek.com';
const provider = 'deepseek-account';
const noReviewYet = 20;
const rejectedByService = 21;
const invalidReply = 22;

async function main() {
  const [archive, credentialPath, model] = process.argv.slice(2);
  const useInstalledPlugin = createRequire(path.join(
    archive, 'dsh', 'node_modules', '@deepseek-ai', 'dsh-desktop-host', 'lib', 'cli.js'
  ));
  let context;
  let llm;
  try {
    const load = (name) => useInstalledPlugin('@deepseek-ai/' + name);
    const { Context } = load('cordis');
    const { default: LocalCredentials } = load('dsh-credentials-local');
    llm = load('dsh-llm');

    class ReviewCredentials extends LocalCredentials {
      async set() { throw new Error('read-only review credentials'); }
      async unset() { throw new Error('read-only review credentials'); }
      async modifyRecord() { throw new Error('read-only review credentials'); }
      async deleteRecord() { throw new Error('read-only review credentials'); }
      async migrateFlatDocument() { throw new Error('read-only review credentials'); }
    }

    // Compose only authorization and inference. A regular Harness profile
    // loads tools, workspace context, Session logs, and user-installed plugins.
    context = new Context();
    await context.plugin(ReviewCredentials, { path: credentialPath, watch: false });
    await context.plugin(load('dsh-authorization').default);
    await context.plugin(load('dsh-typert-registry').default);
    await context.plugin(load('dsh-deepseek-account').default, { inferenceOrigin: origin });
    const ready = (await context.get('deepseekAccount').getState()).status === 'credential-stored';
    if (process.argv[5] === '--status') {
      // Local account metadata only. Never initialize inference for a status check.
      await new Promise((resolve) => process.stdout.write(JSON.stringify({ ready }), resolve));
      return 0;
    }
    if (!ready) {
      return noReviewYet;
    }

    await context.plugin(llm.default);
    await context.plugin(load('dsh-llm-deepseek-account'), {
      baseURL: origin + '/anthropic',
      thinking: 'disabled',
      reasoningEffort: 'off',
      modelsTimeoutMs: 3500,
    });
    if (context.get('llm').listProviders().map((route) => route.id).join(',') !== provider ||
        ['tools', 'agents', 'fs', 'shell', 'web', 'mcp', 'sessions'].some((name) => context.get(name))) {
      return noReviewYet;
    }
  } catch {
    return noReviewYet;
  }

  const input = [];
  for await (const chunk of process.stdin) input.push(chunk);
  const { System, Input } = JSON.parse(Buffer.concat(input).toString('utf8'));
  if (typeof System !== 'string' || typeof Input !== 'string') return invalidReply;

  const request = {
    provider,
    model,
    reasoningEffort: 'off',
    maxTokens: 1024,
    system: System,
    messages: [llm.createUserMessage({ content: [{ type: 'text', text: Input }] })],
    tools: [],
  };

  let answer = '';
  let finished = false;
  for await (const event of await context.get('llm').stream(request)) {
    if (event.type === 'tool-call-delta' ||
        (event.type === 'block-start' && event.blockType === 'tool-call')) return invalidReply;
    if (event.type === 'block-end') {
      if (!['text', 'reasoning'].includes(event.block.type)) return invalidReply;
      if (event.block.type === 'text') {
        answer += event.block.text;
        if (Buffer.byteLength(answer, 'utf8') > 16384) return invalidReply;
      }
    }
    if (event.type === 'finish') {
      const { reason } = event;
      if (['ACCOUNT_SIGN_IN_REQUIRED', 'ACCOUNT_TOKEN_INVALID', 'ACCOUNT_QUOTA_EXCEEDED'].includes(reason.failure?.code)) {
        return rejectedByService;
      }
      if (reason.kind === 'error' || reason.kind === 'aborted') return 1;
      finished = reason.kind === 'stop';
    }
  }
  if (!finished || answer.trim() === '') return invalidReply;
  await new Promise((resolve, reject) => {
    process.stdout.write(answer.trim(), 'utf8', (error) => error ? reject(error) : resolve());
  });
  return 0;
}

main().then((code) => process.exit(code), () => process.exit(1));

