import { Chip } from '@mantine/core';

export const label = (value?: string) => value?.replaceAll('_', ' ').replace(/^./, s => s.toUpperCase()) || 'Unknown';

export function State({ value }: { value?: string }) {
  const color = ['critical', 'unavailable', 'deny', 'failed'].includes(value ?? '') ? 'red' :
    ['high', 'unverified', 'degraded'].includes(value ?? '') ? 'orange' : ['healthy', 'supported', 'resolved', 'current', 'observed'].includes(value ?? '') ? 'teal' :
    ['off', 'inactive', 'disabled', 'offline', 'unconfirmed', 'inapplicable', 'withheld', 'unsupported', 'not_collected'].includes(value ?? '') ? 'gray' : 'blue';
  return <Chip checked readOnly icon={<span aria-hidden>●</span>} styles={{ label: { cursor: 'default' } }} tabIndex={-1} size="xs" color={color} variant="light">{label(value)}</Chip>;
}
