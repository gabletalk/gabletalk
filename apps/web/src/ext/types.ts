import type { Conversation, Message } from '@app/client-sdk';
import type { ComponentType, ReactNode } from 'react';
import type { IconName } from '../components/Icon';

// Extension points for optional modules. The core never names a module: the
// build puts the modules it finds into `webModules` (src/ext/index.ts) and the core renders
// their slots. Without modules every slot is empty and the UI is unchanged.

/** What a module adds to one message row. */
export interface MessageSlots {
  /** A button in the message toolbar. */
  action?: ReactNode;
  /** Content under the message body. */
  below?: ReactNode;
  /** A dialog or other overlay owned by the row. */
  overlay?: ReactNode;
}

/** A page of the admin console with its own entry in the side navigation. */
export interface AdminPage {
  /** Path under /admin/ (one segment). */
  path: string;
  /** i18n key of the navigation entry. */
  title: string;
  icon: IconName;
  /** Shown to owners only; the server enforces the same rule. */
  ownerOnly?: boolean;
  component: ComponentType;
}

/** A page outside the signed-in app (no sign-in needed), e.g. a download page. */
export interface PublicPage {
  /** Absolute path, e.g. "/download". */
  path: string;
  component: ComponentType;
}

export interface WebModule {
  /** Same name as the server module (workspace.modules). */
  name: string;
  /**
   * A React hook called for every message row. It must call the same hooks on every render;
   * a module whose server side is off returns no slots.
   */
  useMessage?: (m: Message, ctx: { selfId: string }) => MessageSlots;
  /** Sections on Admin → Third-party services (owner only). */
  adminServices?: ComponentType[];
  /** Pages of the admin console, listed after the core pages. */
  adminPages?: AdminPage[];
  /** Pages anyone can open without signing in. */
  publicPages?: PublicPage[];
  /** Buttons at the start of a conversation's header actions; `member` is false while previewing a channel. */
  conversationHeader?: ComponentType<{ conversation: Conversation; member: boolean }>;
  /** Rendered once inside the signed-in app, above the pages (e.g. dialogs and floating panels). */
  appOverlay?: ComponentType;
  /**
   * Renders a system message the module recognises (by its meta), or returns null to leave it
   * to the next module and finally to the plain body text. Not a hook: no React hooks inside.
   */
  systemMessage?: (m: Message) => ReactNode | null;
}
