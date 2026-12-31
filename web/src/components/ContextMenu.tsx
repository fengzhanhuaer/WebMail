import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';

export interface ContextMenuItem {
  id: string;
  label?: string;
  icon?: React.ReactNode;
  danger?: boolean;
  disabled?: boolean;
  divider?: boolean;
  onSelect?: () => void;
}

export interface ContextMenuState {
  x: number;
  y: number;
  title?: string;
  items: ContextMenuItem[];
}

interface ContextMenuProps {
  menu: ContextMenuState | null;
  onClose: () => void;
}

export const ContextMenu: React.FC<ContextMenuProps> = ({ menu, onClose }) => {
  const menuRef = useRef<HTMLDivElement | null>(null);
  const [pos, setPos] = useState<{ left: number; top: number }>({ left: 0, top: 0 });
  const supportsPopover =
    typeof HTMLElement !== 'undefined' && Object.hasOwn(HTMLElement.prototype, 'popover');

  // Promote to top-layer via native Popover API, measure real dimensions, clamp inside viewport,
  // and focus the first enabled item — all before first paint so menus near bottom/right edges never clip.
  useLayoutEffect(() => {
    const el = menuRef.current as (HTMLDivElement & {
      showPopover?: () => void;
      hidePopover?: () => void;
      matches?: (s: string) => boolean;
    }) | null;
    if (!menu || !el) return;

    if (supportsPopover && typeof el.showPopover === 'function') {
      try {
        if (!el.matches?.(':popover-open')) {
          el.showPopover();
        }
      } catch {
        // Fallback to fixed overlay positioning if top-layer promotion is unavailable
      }
    }

    const rect = el.getBoundingClientRect();
    const pad = 8;
    const vw = window.innerWidth;
    const vh = window.innerHeight;

    // Flip upward/leftward when cursor is close to viewport edges, then clamp safely within [pad, max]
    let left = menu.x;
    if (left + rect.width + pad > vw) {
      left = menu.x - rect.width;
    }
    left = Math.min(Math.max(pad, left), Math.max(pad, vw - rect.width - pad));

    let top = menu.y;
    if (top + rect.height + pad > vh) {
      top = menu.y - rect.height;
    }
    top = Math.min(Math.max(pad, top), Math.max(pad, vh - rect.height - pad));

    el.style.left = `${left}px`;
    el.style.top = `${top}px`;
    setPos({ left, top });

    const firstBtn = el.querySelector<HTMLButtonElement>('button[role="menuitem"]:not(:disabled)');
    firstBtn?.focus({ preventScroll: true });

    if (supportsPopover && typeof el.showPopover === 'function') {
      const onToggle = (ev: Event) => {
        const te = ev as Event & { newState?: string };
        if (te.newState === 'closed') {
          onClose();
        }
      };
      el.addEventListener('toggle', onToggle);
      return () => {
        el.removeEventListener('toggle', onToggle);
        try {
          if (el.matches?.(':popover-open')) {
            el.hidePopover?.();
          }
        } catch {
          // ignore
        }
      };
    }

    // Fallback dismiss listeners when native Popover API is unavailable
    const onPointerDown = (e: PointerEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        onClose();
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('pointerdown', onPointerDown, true);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown, true);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [menu, onClose, supportsPopover]);

  // Dismiss when viewport resizes or scrolls so menu never floats detached from its context
  useEffect(() => {
    if (!menu) return;
    const dismiss = () => onClose();
    window.addEventListener('resize', dismiss);
    window.addEventListener('scroll', dismiss, true);
    return () => {
      window.removeEventListener('resize', dismiss);
      window.removeEventListener('scroll', dismiss, true);
    };
  }, [menu, onClose]);

  if (!menu) return null;

  const handleMenuKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Escape') {
      e.preventDefault();
      onClose();
      return;
    }
    const items = Array.from(
      menuRef.current?.querySelectorAll<HTMLButtonElement>('button[role="menuitem"]:not(:disabled)') || []
    );
    if (items.length === 0) return;
    const currentIdx = items.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      items[(currentIdx + 1 + items.length) % items.length]?.focus();
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      items[(currentIdx - 1 + items.length) % items.length]?.focus();
    } else if (e.key === 'Home') {
      e.preventDefault();
      items[0]?.focus();
    } else if (e.key === 'End') {
      e.preventDefault();
      items[items.length - 1]?.focus();
    }
  };

  return (
    <div
      ref={menuRef}
      {...(supportsPopover ? ({ popover: 'auto' } as any) : {})}
      role="menu"
      aria-label={menu.title || '快捷操作菜单'}
      onKeyDown={handleMenuKeyDown}
      onContextMenu={(e) => e.preventDefault()}
      className="fixed z-50 m-0 min-w-[196px] max-w-[260px] max-h-[calc(100dvh-16px)] overflow-y-auto rounded-xl border py-1.5 shadow-xl outline-none select-none"
      style={{
        left: `${pos.left}px`,
        top: `${pos.top}px`,
        background: 'var(--bg-surface)',
        borderColor: 'var(--border-strong)',
        color: 'var(--text-primary)',
      }}
    >
      {menu.title && (
        <div
          className="px-3 py-1.5 text-[11px] font-medium truncate border-b mb-1"
          style={{ color: 'var(--text-muted)', borderColor: 'var(--border-subtle)' }}
          title={menu.title}
        >
          {menu.title}
        </div>
      )}
      {menu.items.map((item) => {
        if (item.divider) {
          return (
            <div
              key={item.id}
              role="separator"
              className="my-1 border-t"
              style={{ borderColor: 'var(--border-subtle)' }}
            />
          );
        }
        return (
          <button
            key={item.id}
            type="button"
            role="menuitem"
            disabled={item.disabled}
            onClick={() => {
              onClose();
              item.onSelect?.();
            }}
            className={`w-full flex items-center gap-2.5 px-3 py-1.5 text-left text-[12.5px] transition-colors cursor-pointer disabled:opacity-45 disabled:cursor-not-allowed focus:outline-none ${
              item.danger
                ? 'text-red-500 hover:bg-red-500/10 focus:bg-red-500/10'
                : 'hover:bg-black/5 dark:hover:bg-white/10 focus:bg-black/5 dark:focus:bg-white/10'
            }`}
          >
            {item.icon && <span className="shrink-0 opacity-85">{item.icon}</span>}
            <span className="truncate flex-1">{item.label}</span>
          </button>
        );
      })}
    </div>
  );
};
