'use client';

// D6: the auth-phase store is a leaf (lib); domain re-exports it for the
// surfaces that already import this path.
export * from '@/lib/auth-state';
export { authWhoami, fetchAccess, hasOperatorBearer } from '@/lib/api';
