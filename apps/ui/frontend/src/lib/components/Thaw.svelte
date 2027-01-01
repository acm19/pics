<script>
  import { onMount, onDestroy } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { Thaw } from '../../../bindings/github.com/acm19/pics/apps/ui/app.js';
  import { subscribeProgress } from '../progressEvents.js';
  import { activeOperation, isOtherOperationActive } from '../operationStore.js';
  import { years, months, formatDateFilter, isDateRangeValid, formatError } from '../dateFilter.js';
  import { THAW_TIERS, validateThawOptions, formatThawSummary } from '../thawHelpers.js';

  let bucket = '';
  let tier = 'Bulk';
  let restoreDays = 7;
  let maxConcurrency = 5;
  let fromYear = '';
  let fromMonth = '';
  let toYear = '';
  let toMonth = '';
  let isProcessing = false;
  let progress = { stage: '', current: 0, total: 0, message: '', file: '' };
  let error = '';
  let successMessage = '';

  let unsubscribeProgress = null;

  const tiers = THAW_TIERS;

  // Build filter strings from selectors
  $: fromFilter = formatDateFilter(fromYear, fromMonth);
  $: toFilter = formatDateFilter(toYear, toMonth);
  $: dateRangeValid = isDateRangeValid(fromYear, fromMonth, toYear, toMonth);

  // Clear month when year is cleared
  $: if (!fromYear) fromMonth = '';
  $: if (!toYear) toMonth = '';

  onMount(() => {
    try {
      unsubscribeProgress = subscribeProgress(Events, (data) => {
        if (isProcessing) progress = data;
      }, 'thaw:progress');
    } catch (err) {
      error = formatError(err);
    }
  });

  onDestroy(() => {
    if (typeof unsubscribeProgress === 'function') {
      unsubscribeProgress();
      unsubscribeProgress = null;
    }
  });

  async function startThaw() {
    if (isDisabled) return;

    const validated = validateThawOptions({
      bucket,
      tier,
      dateRangeValid,
      restoreDays,
      maxConcurrency,
    });
    if (validated.error) {
      successMessage = '';
      error = validated.error;
      return;
    }

    if (!activeOperation.tryStart('thaw')) return;
    isProcessing = true;
    error = '';
    successMessage = '';
    progress = { stage: '', current: 0, total: 0, message: '', file: '' };

    try {
      await Thaw({
        bucket: validated.bucket,
        fromFilter,
        toFilter,
        tier: validated.tier,
        restoreDays: validated.restoreDays,
        maxConcurrency: validated.maxConcurrency,
      });
      const checkedCount = progress.total;
      successMessage = formatThawSummary(checkedCount);
      progress = {
        stage: 'completed',
        current: checkedCount,
        total: checkedCount,
        message: successMessage,
        file: '',
      };
    } catch (err) {
      error = formatError(err);
    } finally {
      isProcessing = false;
      activeOperation.finish('thaw');
    }
  }

  $: anotherOperationActive = isOtherOperationActive($activeOperation, 'thaw');
  $: isDisabled = isProcessing || anotherOperationActive;
  $: progressPercent = progress.total > 0 ? Math.round((progress.current / progress.total) * 100) : 0;
</script>

<div class="thaw">
  <h2>Thaw from Glacier</h2>
  <p class="description">
    Initiate AWS S3 Glacier / Deep Archive retrieval requests for archived backups before downloading them
    with Restore from S3.
  </p>

  <div class="form">
    <div class="form-group">
      <label for="thaw-bucket">S3 Bucket Name</label>
      <input type="text" id="thaw-bucket" bind:value={bucket} placeholder="my-backup-bucket" disabled={isDisabled} />
    </div>

    <div class="form-group">
      <label for="thaw-tier">Retrieval Tier</label>
      <select id="thaw-tier" bind:value={tier} disabled={isDisabled}>
        {#each tiers as option}
          <option value={option.value}>{option.label}</option>
        {/each}
      </select>
      <small>Backups uploaded by Pics use Glacier Deep Archive, which supports Bulk and Standard tiers.</small>
    </div>

    <div class="form-row">
      <div class="form-group">
        <label for="thaw-days">Restore Availability (days)</label>
        <input type="number" id="thaw-days" bind:value={restoreDays} min="1" max="365" step="1" disabled={isDisabled} />
        <small>Number of days thawed copies stay downloadable</small>
      </div>

      <div class="form-group">
        <label for="thaw-concurrency">Max Concurrency (1-500)</label>
        <input type="number" id="thaw-concurrency" bind:value={maxConcurrency} min="1" max="500" step="1" disabled={isDisabled} />
        <small>Concurrent S3 archive checks and thaw requests</small>
      </div>
    </div>

    <div class="form-group">
      <label for="thaw-from-year">From (optional)</label>
      <div class="date-filter">
        <select id="thaw-from-year" aria-label="From year" bind:value={fromYear} disabled={isDisabled}>
          <option value="">Any year</option>
          {#each years as year}
            <option value={year}>{year}</option>
          {/each}
        </select>
        <select id="thaw-from-month" aria-label="From month" bind:value={fromMonth} disabled={isDisabled || !fromYear}>
          <option value="">All months</option>
          {#each months as month}
            <option value={month.value}>{month.label}</option>
          {/each}
        </select>
      </div>
      <small>Leave empty to thaw from the earliest archive</small>
    </div>

    <div class="form-group">
      <label for="thaw-to-year">To (optional)</label>
      <div class="date-filter">
        <select id="thaw-to-year" aria-label="To year" bind:value={toYear} disabled={isDisabled}>
          <option value="">Any year</option>
          {#each years as year}
            <option value={year}>{year}</option>
          {/each}
        </select>
        <select id="thaw-to-month" aria-label="To month" bind:value={toMonth} disabled={isDisabled || !toYear}>
          <option value="">All months</option>
          {#each months as month}
            <option value={month.value}>{month.label}</option>
          {/each}
        </select>
      </div>
      <small>Leave empty to thaw up to the latest archive</small>
    </div>

    {#if !dateRangeValid}
      <p class="validation-error">From date must not be after To date.</p>
    {/if}

    <button class="btn-primary" onclick={startThaw} disabled={isDisabled || !bucket.trim() || !dateRangeValid}>
      {isProcessing ? 'Requesting Thaw...' : anotherOperationActive ? 'Another operation is in progress...' : 'Start Glacier Thaw'}
    </button>
  </div>

  {#if isProcessing || progress.stage}
    <div class="progress-section">
      <div class="progress-info">
        <strong>{progress.stage}</strong>
        {#if progress.message}
          <p>{progress.message}</p>
        {/if}
        {#if progress.file}
          <p class="file-name">{progress.file}</p>
        {/if}
      </div>
      {#if progress.total > 0}
        <div class="progress-bar">
          <div class="progress-bar-fill" style="width: {progressPercent}%"></div>
          <div class="progress-bar-text">{progressPercent}%</div>
        </div>
      {/if}
    </div>
  {/if}

  {#if error}
    <div class="alert alert-error">
      <strong>Error:</strong> {error}
    </div>
  {/if}

  {#if successMessage}
    <div class="alert alert-success">
      {successMessage}
    </div>
  {/if}
</div>

<style>
  .thaw {
    max-width: 800px;
  }

  h2 {
    margin: 0 0 8px 0;
    font-size: 24px;
  }

  .description {
    margin: 0 0 24px 0;
    color: var(--text-secondary);
    font-size: 14px;
  }

  .form {
    background-color: var(--secondary-bg);
    padding: 24px;
    border-radius: 8px;
    margin-bottom: 24px;
  }

  .form-row {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 16px;
  }

  .btn-primary {
    width: 100%;
    padding: 12px;
    font-size: 16px;
    margin-top: 8px;
  }

  .progress-section {
    background-color: var(--secondary-bg);
    padding: 24px;
    border-radius: 8px;
    margin-bottom: 16px;
  }

  .progress-info {
    margin-bottom: 16px;
  }

  .progress-info strong {
    text-transform: capitalize;
    display: block;
    margin-bottom: 8px;
    color: var(--accent);
  }

  .progress-info p {
    margin: 4px 0;
    font-size: 14px;
  }

  .file-name {
    font-size: 12px;
    color: var(--text-secondary);
    font-family: monospace;
    word-break: break-all;
  }

  .alert {
    padding: 16px;
    border-radius: 8px;
    margin-bottom: 16px;
  }

  .alert-error {
    background-color: rgba(244, 67, 54, 0.1);
    border: 1px solid var(--error);
    color: var(--error);
  }

  .alert-success {
    background-color: rgba(76, 175, 80, 0.1);
    border: 1px solid var(--success);
    color: var(--success);
  }

  .validation-error {
    margin: 0 0 12px 0;
    font-size: 13px;
    color: var(--error);
  }

  small {
    display: block;
    margin-top: 4px;
    font-size: 12px;
    color: var(--text-secondary);
  }

  .date-filter {
    display: flex;
    gap: 8px;
  }

  .date-filter select {
    flex: 1;
  }
</style>
