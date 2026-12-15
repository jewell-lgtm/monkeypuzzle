import type { Props as Frame } from '../components/MuxFrame.astro';

export const multiplexers = ['tmux', 'herdr'] as const;

function editorFrame(mux: Frame['mux']): Frame {
  const shared = { mux, project: 'shop', pieces: ['preserve-basket', 'payment-timeout'] };
  return {
    ...shared, active: 'preserve-basket', tab: 'nvim',
    lines: ['basket.ts [+]', '  mergeBasket(guest, user)', '  ▏'],
  };
}

export function pickerFrame(mux: Frame['mux']): Frame {
  return { ...editorFrame(mux), picker: { query: 'pay', target: 'payment-timeout' } };
}

export function switchDemo(mux: Frame['mux']): Frame[] {
  const editor = editorFrame(mux);
  return [
    editor,
    pickerFrame(mux),
    { ...editor, active: 'payment-timeout', tab: 'logs', lines: ['$ tail callback.log', '504  gateway timeout'] },
    editor,
  ];
}
