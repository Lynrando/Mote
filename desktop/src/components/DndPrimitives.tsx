import React from 'react';
import {
  PointerSensor,
  useDraggable,
  useDroppable,
  useSensor,
  useSensors,
} from '@dnd-kit/core';
import { useSortable } from '@dnd-kit/sortable';
import { CSS } from '@dnd-kit/utilities';

/** Shared pointer sensor with 6px distance guard so clicks and focus never feel sticky. */
export function useMoteDndSensors() {
  return useSensors(
    useSensor(PointerSensor, {
      activationConstraint: { distance: 6 },
    }),
  );
}

export function DroppableZone({
  id,
  data,
  className = '',
  overClassName = 'ring-2 ring-[var(--mote-accent)] bg-[var(--mote-accent-soft)]/35',
  children,
}: {
  id: string;
  data?: Record<string, unknown>;
  className?: string;
  overClassName?: string;
  children: React.ReactNode;
}) {
  const { isOver, setNodeRef } = useDroppable({ id, data });
  return (
    <div
      ref={setNodeRef}
      className={`transition-[background-color,box-shadow] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-fade)] ${className} ${
        isOver ? overClassName : ''
      }`}
    >
      {children}
    </div>
  );
}

export function DraggableSurface({
  id,
  data,
  className = '',
  style,
  onClick,
  onMouseEnter,
  onKeyDown,
  children,
  ...rest
}: {
  id: string;
  data?: Record<string, unknown>;
  className?: string;
  style?: React.CSSProperties;
  onClick?: React.MouseEventHandler<HTMLDivElement>;
  onMouseEnter?: React.MouseEventHandler<HTMLDivElement>;
  onKeyDown?: React.KeyboardEventHandler<HTMLDivElement>;
  children: React.ReactNode;
} & Record<string, unknown>) {
  const { attributes, listeners, setNodeRef, transform, isDragging } = useDraggable({ id, data });
  const mergedStyle: React.CSSProperties = {
    ...style,
    transform: transform ? CSS.Translate.toString(transform) : undefined,
    opacity: isDragging ? 0.35 : 1,
  };
  return (
    <div
      ref={setNodeRef}
      style={mergedStyle}
      onClick={onClick}
      onMouseEnter={onMouseEnter}
      onKeyDown={onKeyDown}
      {...listeners}
      {...attributes}
      {...rest}
      className={className}
    >
      {children}
    </div>
  );
}

export function SortableSurface({
  id,
  className = '',
  style,
  onClick,
  onMouseEnter,
  children,
}: {
  id: string;
  className?: string;
  style?: React.CSSProperties;
  onClick?: React.MouseEventHandler<HTMLDivElement>;
  onMouseEnter?: React.MouseEventHandler<HTMLDivElement>;
  children: React.ReactNode;
}) {
  const { attributes, listeners, setNodeRef, transform, transition, isDragging } = useSortable({ id });
  const mergedStyle: React.CSSProperties = {
    ...style,
    transform: CSS.Transform.toString(transform),
    transition,
    opacity: isDragging ? 0.45 : 1,
    zIndex: isDragging ? 30 : undefined,
  };
  return (
    <div
      ref={setNodeRef}
      style={mergedStyle}
      onClick={onClick}
      onMouseEnter={onMouseEnter}
      {...listeners}
      {...attributes}
      className={className}
    >
      {children}
    </div>
  );
}
