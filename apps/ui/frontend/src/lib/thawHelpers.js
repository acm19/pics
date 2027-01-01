const MIN_RESTORE_DAYS = 1;
const MAX_RESTORE_DAYS = 365;
const MIN_MAX_CONCURRENCY = 1;
const MAX_MAX_CONCURRENCY = 500;

export const THAW_TIERS = [
  { value: 'Bulk', label: 'Bulk (lowest cost, up to 48 hours for Deep Archive)' },
  { value: 'Standard', label: 'Standard (up to 12 hours for Deep Archive)' },
  { value: 'Expedited', label: 'Expedited (Glacier Flexible Retrieval only, not Deep Archive)' },
];

const VALID_THAW_TIERS = new Set(THAW_TIERS.map((option) => option.value));

/**
 * Parses a strict whole number from a number or non-empty numeric string.
 * @param {unknown} value
 * @returns {number}
 */
function parseWholeNumber(value) {
  if (typeof value === 'number') {
    return Number.isInteger(value) ? value : NaN;
  }
  if (typeof value === 'string') {
    const trimmed = value.trim();
    if (!trimmed) return NaN;
    const parsed = Number(trimmed);
    return Number.isInteger(parsed) ? parsed : NaN;
  }
  return NaN;
}

/**
 * Validates Glacier thaw form inputs and returns either an error message or
 * normalised numeric/string values ready for App.Thaw.
 * @param {{ bucket: unknown, tier?: unknown, dateRangeValid: boolean, restoreDays: unknown, maxConcurrency: unknown }} options
 * @returns {{ error: string } | { bucket: string, tier: string, restoreDays: number, maxConcurrency: number }}
 */
export function validateThawOptions({
  bucket,
  tier = 'Bulk',
  dateRangeValid,
  restoreDays,
  maxConcurrency,
}) {
  const trimmedBucket = typeof bucket === 'string' ? bucket.trim() : '';
  if (!trimmedBucket) {
    return { error: 'Please enter an S3 bucket name' };
  }

  const trimmedTier = typeof tier === 'string' ? tier.trim() : '';
  if (!VALID_THAW_TIERS.has(trimmedTier)) {
    return { error: 'Retrieval tier must be Bulk, Standard, or Expedited' };
  }

  if (!dateRangeValid) {
    return { error: 'Invalid date range: From date must not be after To date' };
  }

  const parsedDays = parseWholeNumber(restoreDays);
  if (!Number.isInteger(parsedDays) || parsedDays < MIN_RESTORE_DAYS || parsedDays > MAX_RESTORE_DAYS) {
    return { error: 'Restore days must be a whole number between 1 and 365' };
  }

  const parsedConcurrency = parseWholeNumber(maxConcurrency);
  if (
    !Number.isInteger(parsedConcurrency) ||
    parsedConcurrency < MIN_MAX_CONCURRENCY ||
    parsedConcurrency > MAX_MAX_CONCURRENCY
  ) {
    return { error: 'Max concurrency must be a whole number between 1 and 500' };
  }

  return {
    bucket: trimmedBucket,
    tier: trimmedTier,
    restoreDays: parsedDays,
    maxConcurrency: parsedConcurrency,
  };
}

/**
 * Formats the post-check completion summary message for a Glacier thaw run.
 * When no positive integer count is available (including when the Wails event
 * bridge delivers progress after the RPC resolves), returns a non-misleading
 * completion message instead of claiming zero archives matched.
 * @param {unknown} checkedCount
 * @returns {string}
 */
export function formatThawSummary(checkedCount) {
  if (!Number.isInteger(checkedCount) || checkedCount <= 0) {
    return 'Thaw request completed. Any archived copies matching your filter that were not already ready or thawing have been requested; run Restore once thawing completes.';
  }
  const archiveWord = checkedCount === 1 ? 'archive' : 'archives';
  return `Checked ${checkedCount} matching ${archiveWord}. Any archived copies not already ready or thawing have been requested; run Restore once thawing completes.`;
}
