import { Button, Group, Text } from '@mantine/core';
import { useEffect, useState, type MouseEvent } from 'react';
import { resumeHelperPairing } from '../../lib/helper-pairing';

export function SignInChoices({ helperPairing = false }: { helperPairing?: boolean }) {
  const [resumeAfterPasswordChange, setResumeAfterPasswordChange] = useState(false);
  const [expired, setExpired] = useState(false);
  useEffect(() => {
    // A required password change ends the session at the controller's home page.
    if (window.location.pathname === '/') setResumeAfterPasswordChange(!!resumeHelperPairing());
  }, []);
  const helper = helperPairing || resumeAfterPasswordChange;
  function checkRequest(event: MouseEvent<HTMLAnchorElement>) {
    if (helper && !resumeHelperPairing()) {
      event.preventDefault();
      setExpired(true);
    }
  }
  if (expired) return <Text role="alert">Reopen ShiftBox Local Helper on this computer to restart pairing.</Text>;
  const suffix = helper ? '?return=helper' : '';
  return (
    <Group>
      <Button component="a" href={'/auth/login' + suffix} onClick={checkRequest}>Sign in</Button>
      <Button component="a" href={'/auth/external' + suffix} onClick={checkRequest} variant="default">Sign in with your organization</Button>
    </Group>
  );
}
