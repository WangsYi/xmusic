import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { ChevronRight } from 'lucide-react';

export interface ContextMenuItem {
  id: string;
  label: string;
  icon?: React.ReactNode;
  shortcut?: string;
  danger?: boolean;
  disabled?: boolean;
  active?: boolean;
  dividerBefore?: boolean;
  children?: ContextMenuItem[];
  onSelect?: () => void;
}

export interface ContextMenuProps {
  open: boolean;
  x: number;
  y: number;
  items: ContextMenuItem[];
  onClose: () => void;
}

const VIEWPORT_PAD = 10;

export const ContextMenu: React.FC<ContextMenuProps> = ({
  open,
  x,
  y,
  items,
  onClose,
}) => {
  const menuRef = useRef<HTMLDivElement | null>(null);
  const [pos, setPos] = useState<{ left: number; top: number }>({ left: x, top: y });
  const [submenuId, setSubmenuId] = useState<string | null>(null);
  const [submenuFlipLeft, setSubmenuFlipLeft] = useState(false);
  const [focusedIndex, setFocusedIndex] = useState<number>(-1);

  useEffect(() => {
    if (!open) {
      setSubmenuId(null);
      setFocusedIndex(-1);
    }
  }, [open]);

  useLayoutEffect(() => {
    if (!open) return;
    const el = menuRef.current;
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const rect = el?.getBoundingClientRect();
    const w = rect?.width || 220;
    const h = rect?.height || 260;

    let left = x;
    let top = y;
    if (left + w + VIEWPORT_PAD > vw) {
      left = Math.max(VIEWPORT_PAD, vw - w - VIEWPORT_PAD);
    }
    if (top + h + VIEWPORT_PAD > vh) {
      top = Math.max(VIEWPORT_PAD, vh - h - VIEWPORT_PAD);
    }
    left = Math.max(VIEWPORT_PAD, left);
    top = Math.max(VIEWPORT_PAD, top);

    setPos({ left, top });
    setSubmenuFlipLeft(left + w + 216 > vw);
  }, [open, x, y, items.length]);

  useEffect(() => {
    if (!open) return;

    const handlePointerDown = (e: PointerEvent) => {
      if (menuRef.current && menuRef.current.contains(e.target as Node)) return;
      onClose();
    };

    const handleKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
        return;
      }
      const selectableIndices = items
        .map((it, idx) => (!it.disabled ? idx : -1))
        .filter((idx) => idx >= 0);
      if (selectableIndices.length === 0) return;

      if (e.key === 'ArrowDown') {
        e.preventDefault();
        const curPos = selectableIndices.indexOf(focusedIndex);
        const nextIdx = selectableIndices[(curPos + 1) % selectableIndices.length];
        setFocusedIndex(nextIdx);
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        const curPos = selectableIndices.indexOf(focusedIndex);
        const nextIdx =
          curPos <= 0
            ? selectableIndices[selectableIndices.length - 1]
            : selectableIndices[curPos - 1];
        setFocusedIndex(nextIdx);
      } else if (e.key === 'Enter' && focusedIndex >= 0) {
        const target = items[focusedIndex];
        if (!target || target.disabled) return;
        e.preventDefault();
        if (target.children && target.children.length > 0) {
          setSubmenuId(target.id);
        } else {
          target.onSelect?.();
          onClose();
        }
      }
    };

    const handleDismiss = () => onClose();

    window.addEventListener('pointerdown', handlePointerDown, true);
    window.addEventListener('keydown', handleKeyDown, true);
    window.addEventListener('scroll', handleDismiss, true);
    window.addEventListener('resize', handleDismiss);
    window.addEventListener('blur', handleDismiss);
    return () => {
      window.removeEventListener('pointerdown', handlePointerDown, true);
      window.removeEventListener('keydown', handleKeyDown, true);
      window.removeEventListener('scroll', handleDismiss, true);
      window.removeEventListener('resize', handleDismiss);
      window.removeEventListener('blur', handleDismiss);
    };
  }, [open, items, focusedIndex, onClose]);

  if (!open || typeof document === 'undefined') return null;

  return createPortal(
    <div
      ref={menuRef}
      role="menu"
      onContextMenu={(e) => e.preventDefault()}
      style={{
        left: `${pos.left}px`,
        top: `${pos.top}px`,
      }}
      className="liquid-glass-sheet xm-context-pop fixed z-[120] min-w-[212px] max-w-[260px] select-none rounded-2xl p-1.5 text-[12.5px] text-[#F5F5F7]"
    >
      {items.map((item, idx) => {
        const hasChildren = Boolean(item.children && item.children.length > 0);
        const isSubOpen = submenuId === item.id;
        const isFocused = focusedIndex === idx;

        return (
          <React.Fragment key={item.id}>
            {item.dividerBefore && (
              <div className="my-1 border-t border-white/[0.08]" role="separator" />
            )}
            <div
              className="relative"
              onMouseEnter={() => {
                setFocusedIndex(idx);
                setSubmenuId(hasChildren ? item.id : null);
              }}
            >
              <button
                type="button"
                role="menuitem"
                disabled={item.disabled}
                onClick={(e) => {
                  e.stopPropagation();
                  if (item.disabled) return;
                  if (hasChildren) {
                    setSubmenuId((prev) => (prev === item.id ? null : item.id));
                    return;
                  }
                  item.onSelect?.();
                  onClose();
                }}
                className={`flex w-full items-center gap-2.5 rounded-xl px-2.5 py-[7px] text-left transition-colors ${
                  item.disabled
                    ? 'cursor-not-allowed text-white/30'
                    : item.danger
                      ? isFocused
                        ? 'bg-[#FA2D48]/18 text-[#FF6B7F]'
                        : 'text-[#FF6B7F]/90 hover:bg-[#FA2D48]/18'
                      : isFocused
                        ? 'bg-white/[0.11] text-white'
                        : item.active
                          ? 'text-[#FA2D48] hover:bg-white/[0.09]'
                          : 'text-[#F5F5F7]/90 hover:bg-white/[0.09] hover:text-white'
                }`}
              >
                {item.icon && (
                  <span
                    className={`flex h-4 w-4 shrink-0 items-center justify-center ${
                      item.active
                        ? 'text-[#FA2D48]'
                        : item.danger
                          ? 'text-[#FF6B7F]'
                          : 'text-white/65'
                    }`}
                  >
                    {item.icon}
                  </span>
                )}
                <span className="min-w-0 flex-1 truncate font-medium">{item.label}</span>
                {item.shortcut && (
                  <span className="shrink-0 text-[10.5px] font-normal text-white/38">
                    {item.shortcut}
                  </span>
                )}
                {hasChildren && (
                  <ChevronRight className="h-3.5 w-3.5 shrink-0 text-white/45" />
                )}
              </button>

              {hasChildren && isSubOpen && (
                <div
                  role="menu"
                  className={`liquid-glass-sheet xm-context-pop absolute top-0 z-[125] max-h-[260px] w-[204px] overflow-y-auto rounded-2xl p-1.5 ${
                    submenuFlipLeft ? 'right-[calc(100%+6px)]' : 'left-[calc(100%+6px)]'
                  }`}
                >
                  {item.children!.map((child) => (
                    <button
                      key={child.id}
                      type="button"
                      role="menuitem"
                      disabled={child.disabled}
                      onClick={(e) => {
                        e.stopPropagation();
                        if (child.disabled) return;
                        child.onSelect?.();
                        onClose();
                      }}
                      className={`flex w-full items-center gap-2 rounded-xl px-2.5 py-[7px] text-left text-[12px] transition-colors ${
                        child.disabled
                          ? 'cursor-not-allowed text-white/30'
                          : 'text-[#F5F5F7]/88 hover:bg-white/[0.11] hover:text-white'
                      }`}
                    >
                      {child.icon && (
                        <span className="flex h-3.5 w-3.5 shrink-0 items-center justify-center text-white/55">
                          {child.icon}
                        </span>
                      )}
                      <span className="min-w-0 flex-1 truncate">{child.label}</span>
                    </button>
                  ))}
                </div>
              )}
            </div>
          </React.Fragment>
        );
      })}
    </div>,
    document.body,
  );
};
