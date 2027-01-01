const currentYear = new Date().getFullYear();

// Year options spanning 1990 to currentYear + 1
export const years = Array.from(
  { length: currentYear + 1 - 1990 + 1 },
  (_, i) => 1990 + i
);

export const months = [
  { value: '01', label: 'January' },
  { value: '02', label: 'February' },
  { value: '03', label: 'March' },
  { value: '04', label: 'April' },
  { value: '05', label: 'May' },
  { value: '06', label: 'June' },
  { value: '07', label: 'July' },
  { value: '08', label: 'August' },
  { value: '09', label: 'September' },
  { value: '10', label: 'October' },
  { value: '11', label: 'November' },
  { value: '12', label: 'December' },
];

/**
 * Formats selected year and optional month as "YYYY" or "MM/YYYY".
 * @param {string|number} year
 * @param {string} month
 * @returns {string}
 */
export function formatDateFilter(year, month) {
  if (!year) return '';
  return month ? `${month}/${year}` : `${year}`;
}

/**
 * Checks that the From date is not after the To date.
 * Year-only From defaults to January; year-only To defaults to December.
 * @param {string|number} fromYear
 * @param {string} fromMonth
 * @param {string|number} toYear
 * @param {string} toMonth
 * @returns {boolean}
 */
export function isDateRangeValid(fromYear, fromMonth, toYear, toMonth) {
  if (!fromYear || !toYear) return true;
  const fy = Number(fromYear);
  const ty = Number(toYear);
  const fm = fromMonth ? Number(fromMonth) : 1;
  const tm = toMonth ? Number(toMonth) : 12;
  return fy < ty || (fy === ty && fm <= tm);
}

/**
 * Formats an unknown error value into a display string.
 * @param {unknown} err
 * @returns {string}
 */
export function formatError(err) {
  if (!err) return 'An unexpected error occurred';
  if (typeof err === 'string') return err;
  if (err instanceof Error && err.message) return err.message;
  return String(err);
}
