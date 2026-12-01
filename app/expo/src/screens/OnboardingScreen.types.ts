export interface OnboardingScreenProps {
  onComplete: (shareTelemetry: boolean) => void | Promise<void>;
}
