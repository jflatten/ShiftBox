import { Group, Paper, Progress, SimpleGrid, Stack, Text, Title, UnstyledButton } from '@mantine/core';
import { label } from './agent-timeline';
import type { Page } from './queries';
import styles from './security.module.css';

export function Metrics({ data, open }: { data: Page; open: (blocked: boolean) => void }) {
  const metrics = [
    { name: 'findings', count: data.findingCount, hint: 'Grouped alerts' },
    { name: 'occurrences', count: data.occurrenceCount, hint: 'Individual events' },
    { name: 'blocked', count: data.blockedCount, hint: 'Enforced denials only' },
  ];
  return <SimpleGrid cols={{ base: 1, xs: 3 }} spacing="sm">
    {metrics.map(({ name, count, hint }) =>
      <UnstyledButton className={styles.metric} key={name} aria-label={count + ' ' + name} onClick={() => open(name === 'blocked')}>
        <Group justify="space-between"><Text fw={600}>{label(name)}</Text><Text c="violet" aria-hidden>→</Text></Group>
        <Text size="2rem" fw={500} lh={1.4}>{count}</Text>
        <Text size="sm" c="dimmed">{hint}</Text>
      </UnstyledButton>)}
  </SimpleGrid>;
}

export function Activity({ data, open }: { data: Page; open: (title: string, name: string) => void }) {
  const groups = { Severity: data.severities, 'Review state': data.states, Source: data.sources, 'Daily occurrences (UTC)': data.trends };
  return <SimpleGrid cols={{ base: 1, sm: 2, xl: 4 }} spacing="sm">
    {Object.entries(groups).map(([title, counts]) => {
      const rows = Object.entries<number>(counts ?? {});
      if (counts === data.trends) rows.sort(([a], [b]) => b.localeCompare(a));
      if (!rows.length) return null;
      const total = rows.reduce((sum, [, count]) => sum + count, 0);
      return <Paper key={title} withBorder p="sm">
        <Title order={3} size="md" px={8} mb="xs">{title}</Title>
        <Stack gap={2} className={styles.breakdown}>
          {rows.map(([name, count]) => <UnstyledButton className={styles.bar} key={name} onClick={() => open(title, name)}>
            <Group justify="space-between" mb={4}>
              <Text size="sm">{label(name)}</Text><Text size="sm" fw={600}>{count}</Text>
            </Group>
            <Progress aria-hidden size={5} value={100 * count / (total || 1)}
              color={name === 'critical' ? 'red' : name === 'high' ? 'orange' : 'violet'} />
          </UnstyledButton>)}
        </Stack>
      </Paper>;
    })}
  </SimpleGrid>;
}
