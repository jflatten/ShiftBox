import { ActionIcon, Code, Group, Modal, Stack, Text, Tooltip, VisuallyHidden } from '@mantine/core';
import { useClipboard } from '@mantine/hooks';

const sshLabel = 'Connect with SSH';
const copyLabel = 'Copy SSH command';
const tooltipEvents = { hover: true, focus: true, touch: false };

export async function workspaceSSHAlias(workspaceId: string, accountId: string, signal: AbortSignal): Promise<string | null> {
  signal.throwIfAborted();
  const params = new URLSearchParams({ workspace: workspaceId, account: accountId });
  const options = { signal: AbortSignal.any([signal, AbortSignal.timeout(8_000)]), credentials: 'omit',
    cache: 'no-store', redirect: 'error', targetAddressSpace: 'loopback' } as const;
  try {
    const response = await fetch(`http://127.0.0.1:48652/v1/ssh-alias?${params}`, options);
    if (!response.ok) return null;
    const { alias } = await response.json();
    return typeof alias === 'string' && /^shiftbox-[a-z0-9-]{1,54}$/.test(alias) && alias === alias.trim() ? alias : null;
  } catch {
    signal.throwIfAborted();
    return null;
  }
}

export function WorkspaceSSHIcon() {
  return <svg aria-hidden="true" width="33" height="33" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5">
          <rect x="2.75" y="4.75" width="18.5" height="14.5" rx="1" />
          <path d="m6.5 8.5 3 3-3 3m5.5 0h4.5" />
        </svg>;
}

export function WorkspaceSSHDialog({ alias, close }: { alias: string; close: () => void }) {
  const clipboard = useClipboard({ timeout: 2_000 });
  const command = `ssh ${alias}`;
  return <Modal opened onClose={close} title={sshLabel}
      closeButtonProps={{ 'aria-label': 'Close SSH dialog' }} transitionProps={{ duration: 0 }}>
      <Stack gap="sm">
        <Text size="sm">Paste this command into your terminal.</Text>
        <Group gap="xs" wrap="nowrap" align="center">
          <Code block style={{ flex: 1, whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>{command}</Code>
          <Tooltip label={clipboard.copied ? 'Copied' : copyLabel} events={tooltipEvents}>
            <ActionIcon variant="default" size={34} aria-label={copyLabel} onClick={() => clipboard.copy(command)} data-autofocus>
              <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5">
                {clipboard.copied ? <path d="m5 12 4 4L19 6" /> :
                  <><rect x="8" y="8" width="12" height="12" rx="1" /><path d="M16 5V4H4v12h1" /></>}
              </svg>
            </ActionIcon>
          </Tooltip>
        </Group>
        <VisuallyHidden role="status">{clipboard.copied ? 'Copied' : ''}</VisuallyHidden>
        {clipboard.error ? <Text size="sm" role="alert">Clipboard access is unavailable. Select the command to copy it manually.</Text> : null}
      </Stack>
    </Modal>;
}
