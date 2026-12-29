import { useState } from "react";

// Any onClick that returns a promise gets a spinner and is disabled until it settles.
export function Btn({ className = "", onClick, disabled, loading = false, children, ...rest }) {
  const [pending, setPending] = useState(false);
  const busy = pending || loading;

  const handleClick = (e) => {
    if (!onClick || busy || disabled) return;
    const result = onClick(e);
    if (result && typeof result.then === "function") {
      setPending(true);
      Promise.resolve(result)
        .catch(() => {})
        .finally(() => setPending(false));
    }
  };

  return (
    <button
      {...rest}
      className={className}
      onClick={onClick ? handleClick : undefined}
      disabled={disabled || busy}
      aria-busy={busy || undefined}
    >
      {busy ? <span className="spinner" aria-hidden="true" /> : null}
      {children}
    </button>
  );
}
