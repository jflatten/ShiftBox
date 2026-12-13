import { Button, Text } from '@mantine/core';
import { useState } from 'react';
import { resumeHelperPairing } from '../../lib/helper-pairing';
import { loginURL } from '../../lib/login-navigation';

export function SignInChoices({ helperPairing = false }: { helperPairing?: boolean }) {
  const [expired, setExpired] = useState(false);
  if (expired) return <Text role="alert">Reopen ShiftBox Local Helper on this computer to restart pairing.</Text>;
  return (
    <Button component="a" href={loginURL(helperPairing)} onClick={event => {
      if (helperPairing && !resumeHelperPairing()) {
        event.preventDefault();
        setExpired(true);
      }
    }}>Sign in</Button>
  );
}
