'use client';

import { Button, Group, NativeSelect, Paper, Stack, Text } from '@mantine/core';
import { useEffect, useId, useState, type MouseEvent } from 'react';
import type { operations } from '../../../lib/api-types';

type DownloadQuery = NonNullable<operations['downloadWorkspaceSSHHelper']['parameters']['query']>;
type Target = NonNullable<DownloadQuery['target']>;
type Platform = 'windows' | 'macos' | 'unknown';
type Hints = {
  platform?: string;
  mobile?: boolean;
  getHighEntropyValues?: (names: string[]) => Promise<{ architecture?: string; bitness?: string; wow64?: boolean }>;
};

const labels: Record<Target, string> = {
  macos: 'macOS', 'windows-x64': 'Windows 11 (x64)', 'windows-arm64': 'Windows 11 (ARM64)',
};
const windowsTargets: Target[] = ['windows-x64', 'windows-arm64'];
const allTargets: Target[] = [...windowsTargets, 'macos'];
const endpoint = '/api/v1/ssh/helper/download';

function desktopPlatform(browser: Navigator, hints?: Hints): Platform {
  if (hints?.mobile || /Android|iPhone|iPad|iPod|Mobile/i.test(browser.userAgent) ||
      (/Mac/i.test(browser.platform) && browser.maxTouchPoints > 1)) return 'unknown';
  const platform = hints?.platform || browser.platform || browser.userAgent;
  if (/^Win(?:dows|32|64)|Windows NT/i.test(platform)) return 'windows';
  if (/^Mac|Macintosh/i.test(platform)) return 'macos';
  return 'unknown';
}

export function HelperDownload() {
  const [platform, setPlatform] = useState<Platform>('unknown');
  const [suggested, setSuggested] = useState<Target>();
  const [manual, setManual] = useState<Target>();
  const [expanded, setExpanded] = useState(false);
  const [origin, setOrigin] = useState('');
  const [copyStatus, setCopyStatus] = useState('');
  const [downloading, setDownloading] = useState(false);
  const [downloadError, setDownloadError] = useState('');
  const choicesId = useId();
  useEffect(() => {
    setOrigin(window.location.origin);
    const hints = (navigator as Navigator & { userAgentData?: Hints }).userAgentData;
    const os = desktopPlatform(navigator, hints);
    setPlatform(os);
    if (os === 'macos') setSuggested('macos');
    const readHints = hints?.getHighEntropyValues?.bind(hints);
    if (os !== 'windows' || !readHints) return;
    let mounted = true;
    void (async () => {
      try {
        const data = await readHints(['architecture', 'bitness', 'wow64']);
        if (!mounted || data.bitness !== '64' || data.wow64) return;
        if (data.architecture === 'x86') setSuggested('windows-x64');
        if (data.architecture === 'arm') setSuggested('windows-arm64');
      } catch {
        // Browsers can withhold high-entropy hints. Keep the architecture chooser.
      }
    })();
    return () => { mounted = false; };
  }, []);

  const target = manual ?? suggested;
  const showAll = expanded || platform === 'unknown';
  const needsArchitecture = platform === 'windows' && !suggested && manual !== 'macos';
  const href = target === 'macos' ? endpoint : endpoint + '?target=' + target;

  async function copyOrigin() {
    try {
      await navigator.clipboard.writeText(origin);
      setCopyStatus('Controller URL copied.');
    } catch {
      setCopyStatus('Select and copy the address manually.');
    }
  }

  async function download(event: MouseEvent<HTMLAnchorElement>) {
    event.preventDefault();
    if (!target || downloading) return;
    setDownloading(true);
    setDownloadError('');
    try {
      const response = await fetch(href, { cache: 'no-store', credentials: 'same-origin', redirect: 'error' });
      if (!response.ok) {
        if (response.status === 404) {
          setDownloadError('The ' + labels[target] + ' download is unavailable on this controller.');
        } else if (response.status === 401 || response.status === 403) {
          setDownloadError('Sign in with an account that has workspace access, then try again.');
        } else {
          setDownloadError('The download failed. Try again.');
        }
        return;
      }
      const objectUrl = URL.createObjectURL(await response.blob());
      const link = document.createElement('a');
      link.href = objectUrl;
      link.download = target === 'macos' ? 'ShiftBox-Local-Helper.dmg' : 'ShiftBox-Local-Helper-' + target + '.exe';
      link.click();
      // Let the browser take ownership of the download before releasing its backing data.
      window.setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
    } catch {
      setDownloadError('The download failed. Check your connection and try again.');
    } finally {
      setDownloading(false);
    }
  }

  return <Paper withBorder radius="md" p="lg"><Stack gap="md">
    {target && <Group><Button component="a" href={href} download onClick={download} loading={downloading}>
      Download for {labels[target]}
    </Button></Group>}
    {downloading && <Text role="status">Downloading the installer…</Text>}
    {downloadError && <Text role="alert" c="red">{downloadError}</Text>}
    {platform !== 'unknown' && <Group>
      <Button variant="subtle" aria-expanded={expanded} aria-controls={choicesId} onClick={() => setExpanded(!expanded)}>
        Other downloads
      </Button>
    </Group>}
    <div id={choicesId} hidden={!showAll && !needsArchitecture}>
      {(showAll || needsArchitecture) && <NativeSelect
        label={showAll ? 'Download platform' : 'Windows architecture'}
        description={needsArchitecture ? 'Find your architecture in Settings → System → About → System type.' : undefined}
        value={target ?? ''} disabled={downloading}
        onChange={event => { setManual(event.currentTarget.value as Target); setDownloadError(''); }}
      >
        <option disabled value="">Choose a download</option>
        {(showAll ? allTargets : windowsTargets).map(value => <option key={value} value={value}>{labels[value]}</option>)}
      </NativeSelect>}
    </div>
    {target === 'macos' && <Stack gap="xs">
      <Text size="sm">Open the disk image in Finder. Drag ShiftBox Local Helper from the disk image to your Applications folder (~/Applications). If the folder is missing, choose Go → Home and create an Applications folder in your home folder.</Text>
      <Text size="sm">Eject the disk image and open the installed copy from ~/Applications. Click the ShiftBox icon in the menu bar and choose Pair Helper… to start browser approval. If macOS asks for login item approval, open System Settings → General → Login Items.</Text>
    </Stack>}
    {target && target !== 'macos' && <Text size="sm">Run the {labels[target]} installer. Setup starts ShiftBox Local Helper automatically. On first install, follow the browser prompt to pair.</Text>}
    {origin && <Stack gap={4}>
      <Text fw={600}>Controller URL</Text>
      <Group><Text style={{ overflowWrap: 'anywhere' }}>{origin}</Text>
        <Button variant="default" onClick={copyOrigin}>Copy URL</Button>
      </Group>
      {copyStatus && <Text size="sm" role="status">{copyStatus}</Text>}
    </Stack>}
  </Stack></Paper>;
}
