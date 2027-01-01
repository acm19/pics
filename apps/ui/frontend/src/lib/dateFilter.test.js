import { describe, it } from 'node:test';
import assert from 'node:assert/strict';
import {
  years,
  months,
  formatDateFilter,
  isDateRangeValid,
  formatError,
} from './dateFilter.js';

describe('years and months bounds', () => {
  it('spans 1990 to next year in ascending order', () => {
    const expectedLast = new Date().getFullYear() + 1;
    assert.equal(years[0], 1990);
    assert.equal(years[years.length - 1], expectedLast);
    assert.equal(years.length, expectedLast - 1990 + 1);
    for (let i = 1; i < years.length; i += 1) {
      assert.equal(years[i], years[i - 1] + 1);
    }
  });

  it('lists all twelve zero-padded calendar months', () => {
    assert.equal(months.length, 12);
    assert.deepEqual(months[0], { value: '01', label: 'January' });
    assert.deepEqual(months[11], { value: '12', label: 'December' });
    for (let i = 0; i < months.length; i += 1) {
      assert.equal(months[i].value, String(i + 1).padStart(2, '0'));
    }
  });
});

describe('formatDateFilter', () => {
  it('returns an empty string when year is missing', () => {
    assert.equal(formatDateFilter('', ''), '');
    assert.equal(formatDateFilter('', '05'), '');
    assert.equal(formatDateFilter(0, '05'), '');
    assert.equal(formatDateFilter(null, ''), '');
    assert.equal(formatDateFilter(undefined, '01'), '');
  });

  it('returns YYYY when only year is supplied', () => {
    assert.equal(formatDateFilter(2024, ''), '2024');
    assert.equal(formatDateFilter('2024', ''), '2024');
    assert.equal(formatDateFilter(2024, null), '2024');
  });

  it('returns MM/YYYY when both year and month are supplied', () => {
    assert.equal(formatDateFilter(2024, '03'), '03/2024');
    assert.equal(formatDateFilter('2024', '12'), '12/2024');
  });
});

describe('isDateRangeValid', () => {
  it('accepts ranges with one or both bounds omitted', () => {
    assert.equal(isDateRangeValid('', '', '', ''), true);
    assert.equal(isDateRangeValid(2024, '06', '', ''), true);
    assert.equal(isDateRangeValid('', '', 2024, '06'), true);
    assert.equal(isDateRangeValid(2024, '', '', '06'), true);
  });

  it('defaults year-only From to January and year-only To to December', () => {
    assert.equal(isDateRangeValid(2024, '', 2024, '01'), true);
    assert.equal(isDateRangeValid(2024, '12', 2024, ''), true);
    assert.equal(isDateRangeValid(2024, '', 2024, ''), true);
    assert.equal(isDateRangeValid(2025, '', 2024, ''), false);
    assert.equal(isDateRangeValid(2024, '', 2023, '12'), false);
  });

  it('accepts equal or ascending year and month bounds', () => {
    assert.equal(isDateRangeValid(2024, '06', 2024, '06'), true);
    assert.equal(isDateRangeValid('2024', '06', '2024', '06'), true);
    assert.equal(isDateRangeValid(2024, '05', 2024, '06'), true);
    assert.equal(isDateRangeValid(2023, '12', 2024, '01'), true);
  });

  it('rejects inverted year or month bounds across numeric and string arguments', () => {
    assert.equal(isDateRangeValid(2024, '07', 2024, '06'), false);
    assert.equal(isDateRangeValid('2024', '07', 2024, '06'), false);
    assert.equal(isDateRangeValid(2025, '01', '2024', '12'), false);
    assert.equal(isDateRangeValid(2024, '03', '2024', '04'), true);
  });
});

describe('formatError', () => {
  it('returns the fallback message for nullish or empty values', () => {
    assert.equal(formatError(null), 'An unexpected error occurred');
    assert.equal(formatError(undefined), 'An unexpected error occurred');
    assert.equal(formatError(''), 'An unexpected error occurred');
  });

  it('returns strings directly', () => {
    assert.equal(formatError('bucket name is required'), 'bucket name is required');
  });

  it('extracts Error.message when non-empty and falls back to String(err) otherwise', () => {
    assert.equal(formatError(new Error('network timeout')), 'network timeout');
    assert.equal(formatError(new Error('')), 'Error');
  });

  it('stringifies plain objects and custom values', () => {
    assert.equal(formatError({ code: 500 }), '[object Object]');
    assert.equal(formatError({ toString() { return 'custom failure'; } }), 'custom failure');
  });
});
