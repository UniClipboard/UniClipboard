import type { ReactNode } from 'react';
import { HStack, Text } from '@expo/ui/swift-ui';
import { accessibilityAddTraits, font, frame, lineLimit, padding } from '@expo/ui/swift-ui/modifiers';

const headerLayout = [
  frame({ maxWidth: Infinity, minHeight: 60, alignment: 'leading' }),
  padding({ horizontal: 20 }),
];
const titleStyle = [
  font({ textStyle: 'largeTitle', weight: 'bold' }),
  lineLimit(2),
  frame({ maxWidth: Infinity, alignment: 'leading' }),
  accessibilityAddTraits(['isHeader']),
];

export function IosTabHeader({ title, trailing }: { title: string; trailing?: ReactNode }) {
  return (
    <HStack alignment="center" modifiers={headerLayout}>
      <Text modifiers={titleStyle}>{title}</Text>
      {trailing}
    </HStack>
  );
}
