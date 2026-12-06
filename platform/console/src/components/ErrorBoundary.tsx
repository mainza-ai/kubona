'use client';

import React from 'react';
import { reportError } from '@/lib/api';

interface ErrorBoundaryProps {
  children: React.ReactNode;
  /** Optional surface/panel label shown in the isolated fallback card. */
  label?: string;
  /** When true, Retry resets only this surface boundary instead of reloading the shell. */
  isolate?: boolean;
}

interface ErrorBoundaryState {
  hasError: boolean;
}

// Fail-closed render guard: a throwing child renders the fallback, never a
// half-painted view. All logging funnels through reportError (the future
// Sentry hook) — no ad-hoc console calls here.
export class ErrorBoundary extends React.Component<ErrorBoundaryProps, ErrorBoundaryState> {
  state: ErrorBoundaryState = { hasError: false };

  static getDerivedStateFromError(): ErrorBoundaryState {
    return { hasError: true };
  }

  componentDidCatch(error: unknown, info: React.ErrorInfo): void {
    const tag = this.props.label ? `ErrorBoundary:${this.props.label}` : 'ErrorBoundary';
    reportError(tag, error instanceof Error ? error : new Error(String(error)));
    if (info?.componentStack) {
      reportError(`${tag}:componentStack`, info.componentStack);
    }
  }

  private handleRetry = (): void => {
    if (this.props.isolate) {
      this.setState({ hasError: false });
      return;
    }
    // Fail-closed recovery: a full reload re-boots clean state. Guarded so
    // non-browser runtimes (tests) reset local state instead of crashing.
    if (typeof window !== 'undefined' && typeof window.location?.reload === 'function') {
      window.location.reload();
      return;
    }
    this.setState({ hasError: false });
  };

  render(): React.ReactNode {
    if (this.state.hasError) {
      const scope = this.props.label ? `rendering ${this.props.label}` : 'rendering this view';
      return (
        <div role="alert" data-testid="surface-error-boundary" className="p-6 rounded-card bg-danger-wash border border-danger-edge text-danger-ink space-y-3">
          <p className="text-body-strong font-semibold">Something broke {scope} — nothing loaded, nothing assumed.</p>
          <button
            type="button"
            onClick={this.handleRetry}
            className="px-4 py-1.5 rounded-row bg-fill hover:bg-fill-hover text-text text-label font-semibold border border-border"
          >
            Retry
          </button>
        </div>
      );
    }
    return this.props.children;
  }
}

export default ErrorBoundary;
