import { MultiSelect, Pill, type MultiSelectProps } from '@mantine/core';

// Give each removal button the recipient's name so it also works independently
// of the search input's Backspace and dropdown keyboard controls.
export function RecipientSelect(props: MultiSelectProps) {
  return <MultiSelect searchable comboboxProps={{ withinPortal: false }} {...props}
    renderPill={({ option, onRemove, disabled }) => (
      <Pill withRemoveButton disabled={disabled} onRemove={onRemove}
        removeButtonProps={{ 'aria-label': `Remove ${option.label}`, 'aria-hidden': undefined, tabIndex: 0 }}>
        {option.label}
      </Pill>
    )} />;
}
