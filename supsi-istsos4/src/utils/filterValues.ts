export type MembershipValue = string | number | boolean;

// Lists are stored as arrays so a literal containing a comma stays one value.
// Accept comma-separated strings from older clients and manually edited queries.
export function membershipValues(value: unknown): MembershipValue[] {
  const values = Array.isArray(value)
    ? value
    : typeof value === 'string'
      ? value.split(',').map((v) => v.trim())
      : [value];
  if (
    !values.length ||
    values.some(
      (v) =>
        (typeof v !== 'string' && typeof v !== 'number' && typeof v !== 'boolean') ||
        (typeof v === 'string' && !v.trim()) ||
        (typeof v === 'number' && !Number.isFinite(v))
    )
  ) {
    return [];
  }
  return values;
}
