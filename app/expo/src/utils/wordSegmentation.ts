import { segmentNativeWords } from '@/engine/nativeRuntime';
import { alignSegmentedWords, segmentIntlWords, tokenizeByChar, type SegToken } from './wordSelection';

export * from './wordSelection';

export function tokenizeWords(text: string): SegToken[] {
  if (!text) return [];
  try {
    return alignSegmentedWords(text, segmentNativeWords(text) ?? segmentIntlWords(text));
  } catch {
    return tokenizeByChar(text);
  }
}
