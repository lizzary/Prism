import { useOptimistic, useTransition } from 'react';
import { toast } from '../components/feedback.jsx';

/**
 * A switch that flips the moment it is pressed, while the change is saved; the saved value takes over once the
 * save is done (and wins if it disagrees).
 */
export function useOptimisticToggle(value, save) {
  const [, startTransition] = useTransition();
  const [shown, setShown] = useOptimistic(value);
  const toggle = (next) => startTransition(async () => {
    setShown(next);
    const result = await save(next);
    if (result?.ok === false) toast(result.message, { tone: 'error' });
  });
  return [shown, toggle];
}
