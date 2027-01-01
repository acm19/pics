import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import { THAW_TIERS, validateThawOptions, formatThawSummary } from './thawHelpers.js';

describe('THAW_TIERS', () => {
  it('exposes Bulk, Standard, and Expedited retrieval tiers', () => {
    assert.deepEqual(
      THAW_TIERS.map((option) => option.value),
      ['Bulk', 'Standard', 'Expedited']
    );
  });
});

describe('validateThawOptions', () => {
  it('accepts valid options, trims whitespace, and defaults tier to Bulk', () => {
    assert.deepEqual(
      validateThawOptions({
        bucket: '  my-backup-bucket  ',
        dateRangeValid: true,
        restoreDays: 7,
        maxConcurrency: 5,
      }),
      { bucket: 'my-backup-bucket', tier: 'Bulk', restoreDays: 7, maxConcurrency: 5 }
    );
  });

  it('accepts all allowed retrieval tiers and trims tier whitespace', () => {
    for (const tier of ['Bulk', 'Standard', 'Expedited', '  Standard  ']) {
      assert.deepEqual(
        validateThawOptions({
          bucket: 'photos',
          tier,
          dateRangeValid: true,
          restoreDays: 7,
          maxConcurrency: 5,
        }),
        { bucket: 'photos', tier: tier.trim(), restoreDays: 7, maxConcurrency: 5 }
      );
    }
  });

  it('accepts boundary values for restoreDays and maxConcurrency', () => {
    assert.deepEqual(
      validateThawOptions({
        bucket: 'photos',
        tier: 'Bulk',
        dateRangeValid: true,
        restoreDays: 1,
        maxConcurrency: 1,
      }),
      { bucket: 'photos', tier: 'Bulk', restoreDays: 1, maxConcurrency: 1 }
    );
    assert.deepEqual(
      validateThawOptions({
        bucket: 'photos',
        tier: 'Standard',
        dateRangeValid: true,
        restoreDays: '365',
        maxConcurrency: '500',
      }),
      { bucket: 'photos', tier: 'Standard', restoreDays: 365, maxConcurrency: 500 }
    );
  });

  it('rejects empty or whitespace-only bucket names', () => {
    for (const bucket of ['', '   ', '\t\n', null, undefined]) {
      assert.deepEqual(
        validateThawOptions({
          bucket,
          tier: 'Bulk',
          dateRangeValid: true,
          restoreDays: 7,
          maxConcurrency: 5,
        }),
        { error: 'Please enter an S3 bucket name' }
      );
    }
  });

  it('rejects unknown or non-string retrieval tiers', () => {
    for (const tier of ['', '   ', 'bulk', 'Instant', null, 42]) {
      assert.deepEqual(
        validateThawOptions({
          bucket: 'photos',
          tier,
          dateRangeValid: true,
          restoreDays: 7,
          maxConcurrency: 5,
        }),
        { error: 'Retrieval tier must be Bulk, Standard, or Expedited' }
      );
    }
  });

  it('rejects invalid date ranges', () => {
    assert.deepEqual(
      validateThawOptions({
        bucket: 'photos',
        tier: 'Bulk',
        dateRangeValid: false,
        restoreDays: 7,
        maxConcurrency: 5,
      }),
      { error: 'Invalid date range: From date must not be after To date' }
    );
  });

  it('rejects out-of-range or non-integer restoreDays', () => {
    for (const restoreDays of [0, -1, 366, 1.5, NaN, Infinity, '', '  ', null, true]) {
      assert.deepEqual(
        validateThawOptions({
          bucket: 'photos',
          tier: 'Bulk',
          dateRangeValid: true,
          restoreDays,
          maxConcurrency: 5,
        }),
        { error: 'Restore days must be a whole number between 1 and 365' }
      );
    }
  });

  it('rejects out-of-range or non-integer maxConcurrency', () => {
    for (const maxConcurrency of [0, -1, 501, 2.5, NaN, Infinity, '', '  ', null, true]) {
      assert.deepEqual(
        validateThawOptions({
          bucket: 'photos',
          tier: 'Bulk',
          dateRangeValid: true,
          restoreDays: 7,
          maxConcurrency,
        }),
        { error: 'Max concurrency must be a whole number between 1 and 500' }
      );
    }
  });
});

describe('formatThawSummary', () => {
  it('returns a non-misleading fallback summary for zero, negative, or non-integer counts', () => {
    const fallback =
      'Thaw request completed. Any archived copies matching your filter that were not already ready or thawing have been requested; run Restore once thawing completes.';
    for (const count of [0, -1, -5, 1.5, NaN, Infinity, null, undefined, '3']) {
      assert.equal(formatThawSummary(count), fallback);
    }
  });

  it('uses singular wording for a single archive', () => {
    assert.equal(
      formatThawSummary(1),
      'Checked 1 matching archive. Any archived copies not already ready or thawing have been requested; run Restore once thawing completes.'
    );
  });

  it('uses plural wording for multiple archives', () => {
    assert.equal(
      formatThawSummary(3),
      'Checked 3 matching archives. Any archived copies not already ready or thawing have been requested; run Restore once thawing completes.'
    );
  });
});
