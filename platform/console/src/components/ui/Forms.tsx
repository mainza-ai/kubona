'use client';

import React, { useId } from 'react';

type FieldProps = Omit<React.InputHTMLAttributes<HTMLInputElement>, 'id'> & {
  label: string;
  hint?: string;
  error?: string;
  /** Keep the label for assistive tech but hide it in compact toolbars. */
  hideLabel?: boolean;
};

export function Field({ label, hint, error, hideLabel = false, className = '', ...props }: FieldProps) {
  const id = useId();
  const description = error || hint;
  return (
    <div className={`k-field ${className}`.trim()}>
      <label className={`k-field-label${hideLabel ? ' sr-only' : ''}`} htmlFor={id}>{label}</label>
      <input
        {...props}
        id={id}
        className="k-field-input"
        aria-invalid={error ? true : undefined}
        aria-describedby={description ? `${id}-description` : undefined}
      />
      {description && (
        <span id={`${id}-description`} className={error ? 'k-field-error' : 'k-field-hint'}>
          {description}
        </span>
      )}
    </div>
  );
}

type TextAreaProps = Omit<React.TextareaHTMLAttributes<HTMLTextAreaElement>, 'id'> & {
  label: string;
  hint?: string;
  error?: string;
  hideLabel?: boolean;
  textareaRef?: React.Ref<HTMLTextAreaElement>;
};

export function TextArea({ label, hint, error, hideLabel = false, textareaRef, className = '', ...props }: TextAreaProps) {
  const id = useId();
  const description = error || hint;
  return (
    <div className={`k-field ${className}`.trim()}>
      <label className={`k-field-label${hideLabel ? ' sr-only' : ''}`} htmlFor={id}>{label}</label>
      <textarea
        {...props}
        ref={textareaRef}
        id={id}
        className="k-field-input k-field-textarea"
        aria-invalid={error ? true : undefined}
        aria-describedby={description ? `${id}-description` : undefined}
      />
      {description && (
        <span id={`${id}-description`} className={error ? 'k-field-error' : 'k-field-hint'}>
          {description}
        </span>
      )}
    </div>
  );
}

type FileInputProps = Omit<React.InputHTMLAttributes<HTMLInputElement>, 'type'> & {
  inputRef?: React.Ref<HTMLInputElement>;
};

export function FileInput({ inputRef, ...props }: FileInputProps) {
  return <input {...props} ref={inputRef} type="file" />;
}

export function SearchField(props: Omit<FieldProps, 'type'>) {
  return <Field {...props} type="search" />;
}

type SelectProps = Omit<React.SelectHTMLAttributes<HTMLSelectElement>, 'id'> & {
  label: string;
  hint?: string;
  error?: string;
  hideLabel?: boolean;
  options: { value: string; label: string; disabled?: boolean }[];
};

export function Select({ label, hint, error, hideLabel = false, options, className = '', ...props }: SelectProps) {
  const id = useId();
  const description = error || hint;
  return (
    <div className={`k-field min-w-0 ${className}`.trim()}>
      <label className={`k-field-label${hideLabel ? ' sr-only' : ''}`} htmlFor={id}>{label}</label>
      <select
        {...props}
        id={id}
        className="k-field-input k-field-select w-full min-w-0 max-w-full"
        aria-invalid={error ? true : undefined}
        aria-describedby={description ? `${id}-description` : undefined}
      >
        {options.map((option) => (
          <option key={option.value} value={option.value} disabled={option.disabled}>{option.label}</option>
        ))}
      </select>
      {description && (
        <span id={`${id}-description`} className={error ? 'k-field-error' : 'k-field-hint'}>
          {description}
        </span>
      )}
    </div>
  );
}

export function Checkbox({
  label,
  className = '',
  ...props
}: Omit<React.InputHTMLAttributes<HTMLInputElement>, 'type'> & { label: string }) {
  const id = useId();
  return (
    <label htmlFor={id} className={`k-choice ${className}`.trim()}>
      <input {...props} id={id} type="checkbox" className="k-choice-input" />
      <span>{label}</span>
    </label>
  );
}

export function Toggle({
  label,
  className = '',
  ...props
}: Omit<React.InputHTMLAttributes<HTMLInputElement>, 'type' | 'role'> & { label: string }) {
  const id = useId();
  return (
    <label htmlFor={id} className={`k-choice k-toggle ${className}`.trim()}>
      <input {...props} id={id} type="checkbox" role="switch" className="k-choice-input" />
      <span className="k-toggle-track" aria-hidden="true" />
      <span>{label}</span>
    </label>
  );
}

export function Slider({
  label,
  className = '',
  ...props
}: Omit<React.InputHTMLAttributes<HTMLInputElement>, 'type'> & { label: string }) {
  const id = useId();
  return (
    <div className={`k-field ${className}`.trim()}>
      <label className="k-field-label" htmlFor={id}>{label}</label>
      <input {...props} id={id} type="range" className="k-slider" />
    </div>
  );
}
