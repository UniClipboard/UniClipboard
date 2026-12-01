export interface OnboardingTelemetryStepProps {
  finishing: boolean;
  error: string | null;
  onChoose: (share: boolean) => void;
}
