import React, { useEffect, useRef } from 'react';

export interface CheckboxProps extends Omit<React.InputHTMLAttributes<HTMLInputElement>, 'type'> {
  indeterminate?: boolean;
}

/**
 * Unified Apple macOS 26 Tahoe circular 16×16 checkbox (1:1 main/design/control.go WithSurfaceStyle).
 * Uses native <input type="checkbox"> underneath for keyboard, <label>, Shift+click, and a11y parity.
 */
export function Checkbox({ indeterminate = false, className = '', ...rest }: CheckboxProps) {
  const ref = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (ref.current) {
      ref.current.indeterminate = indeterminate;
    }
  }, [indeterminate]);

  return (
    <input
      ref={ref}
      type="checkbox"
      className={`mote-checkbox ${className}`.trim()}
      {...rest}
    />
  );
}
