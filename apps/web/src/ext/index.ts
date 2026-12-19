// `@app-modules` resolves to src/commercial/index.ts when this checkout has the commercial
// modules, otherwise to src/ext/none.ts (vite.config.ts, tsconfig.json paths).
import type { Message } from '@app/client-sdk';
import { createElement, Fragment, type ReactNode } from 'react';
import type { Conversation } from '@app/client-sdk';
import { modules } from '@app-modules';
import type { AdminPage, MessageSlots, PublicPage, WebModule } from './types';

export type { AdminPage, MessageSlots, PublicPage, WebModule };

/** The optional modules compiled into this build, in a fixed order. */
export const webModules: readonly WebModule[] = modules;

const noSlots = (): MessageSlots => ({});
const messageHooks = webModules.map((m) => m.useMessage ?? noSlots);

/** Calls every module's message hook; the list is fixed per build, so the hook order is stable. */
export function useMessageSlots(m: Message, selfId: string): MessageSlots[] {
  return messageHooks.map((h) => h(m, { selfId }));
}

/** The admin pages of every module, in module order. */
export const moduleAdminPages: readonly AdminPage[] = webModules.flatMap((m) => m.adminPages ?? []);

/** Every module's conversation header buttons, in module order. */
export function ModuleConversationHeader(props: { conversation: Conversation; member: boolean }): ReactNode {
  return createElement(Fragment, null, ...webModules.flatMap((m) => (m.conversationHeader ? [createElement(m.conversationHeader, { key: m.name, ...props })] : [])));
}

/** Every module's app overlay (rendered once in the signed-in app). */
export function ModuleOverlays(): ReactNode {
  return createElement(Fragment, null, ...webModules.flatMap((m) => (m.appOverlay ? [createElement(m.appOverlay, { key: m.name })] : [])));
}

/** A module's rendering of a system message, or null for the plain text. */
export function moduleSystemMessage(m: Message): ReactNode | null {
  for (const x of webModules) {
    const r = x.systemMessage?.(m);
    if (r != null) return r;
  }
  return null;
}

/** The public pages of every module. */
export const modulePublicPages: readonly PublicPage[] = webModules.flatMap((m) => m.publicPages ?? []);
