// Onboarding checklist domain boundary: transport type and fetcher consumed
// by the readiness surfaces instead of importing lib/api directly.
export { fetchOnboardingChecklist, type OnboardingChecklist } from '@/lib/readinessApi';
