<script>
  import { onMount, onDestroy } from 'svelte';
  import { Events } from '@wailsio/runtime';
  import { Parse, SelectDirectory } from '../../../bindings/github.com/acm19/pics/apps/ui/app.js';
  import { subscribeProgress } from '../progressEvents.js';
  import { activeOperation, isOtherOperationActive } from '../operationStore.js';
  import { formatError } from '../dateFilter';

  let sourceDir = '';
  let targetDir = '';
  let compressJPEGs = true;
  let jpegQuality = 50;
  let maxConcurrency = 100;
  let isProcessing = false;
  let progress = { stage: '', current: 0, total: 0, message: '', file: '' };
  let error = '';
  let success = false;

  let unsubscribeProgress = null;

  onMount(() => {
    try {
      unsubscribeProgress = subscribeProgress(Events, (data) => {
        if (isProcessing) progress = data;
      }, 'parse:progress');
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

  async function selectSource() {
    if (isDisabled) return;
    try {
      const dir = await SelectDirectory();
      if (dir) {
        sourceDir = dir;
        error = '';
      }
    } catch (err) {
      error = formatError(err);
    }
  }

  async function selectTarget() {
    if (isDisabled) return;
    try {
      const dir = await SelectDirectory();
      if (dir) {
        targetDir = dir;
        error = '';
      }
    } catch (err) {
      error = formatError(err);
    }
  }

  async function startParse() {
    if (isDisabled) return;

    if (!sourceDir || !targetDir) {
      error = 'Please select both source and target directories';
      return;
    }

    const parsedQuality = Number(jpegQuality);
    if (compressJPEGs && (!Number.isInteger(parsedQuality) || parsedQuality < 1 || parsedQuality > 100)) {
      error = 'JPEG quality must be a whole number between 1 and 100';
      return;
    }

    const parsedConcurrency = Number(maxConcurrency);
    if (!Number.isInteger(parsedConcurrency) || parsedConcurrency < 1 || parsedConcurrency > 500) {
      error = 'Max concurrency must be a whole number between 1 and 500';
      return;
    }

    if (!activeOperation.tryStart('parse')) return;
    isProcessing = true;
    error = '';
    success = false;
    progress = { stage: '', current: 0, total: 0, message: '', file: '' };

    try {
      await Parse({
        sourceDir,
        targetDir,
        compressJPEGs,
        jpegQuality: compressJPEGs ? parsedQuality : 50,
        maxConcurrency: parsedConcurrency,
      });
      success = true;
      progress = { stage: 'completed', current: 0, total: 0, message: 'Processing completed successfully!', file: '' };
    } catch (err) {
      error = formatError(err);
    } finally {
      isProcessing = false;
      activeOperation.finish('parse');
    }
  }

  $: anotherOperationActive = isOtherOperationActive($activeOperation, 'parse');
  $: isDisabled = isProcessing || anotherOperationActive;
  $: progressPercent = progress.total > 0 ? Math.round((progress.current / progress.total) * 100) : 0;
</script>

<div class="parse">
  <h2>Parse & Organise Media Files</h2>
  <p class="description">
    Copy and organise photos, videos (<code>videos/</code>), and paired live videos (<code>live_videos/</code>)
    by date. Optionally compress JPEGs while preserving EXIF metadata.
  </p>

  <div class="form">
    <div class="form-group">
      <label for="source">Source Directory</label>
      <div class="dir-input">
        <input type="text" id="source" bind:value={sourceDir} readonly placeholder="Select source directory..." />
        <button on:click={selectSource} disabled={isDisabled}>Browse</button>
      </div>
    </div>

    <div class="form-group">
      <label for="target">Target Directory</label>
      <div class="dir-input">
        <input type="text" id="target" bind:value={targetDir} readonly placeholder="Select target directory..." />
        <button on:click={selectTarget} disabled={isDisabled}>Browse</button>
      </div>
    </div>

    <div class="form-group">
      <label>
        <input type="checkbox" bind:checked={compressJPEGs} disabled={isDisabled} />
        Compress JPEG images
      </label>
    </div>

    {#if compressJPEGs}
      <div class="form-group">
        <label for="quality">JPEG Quality (1-100)</label>
        <input type="number" id="quality" bind:value={jpegQuality} min="1" max="100" step="1" disabled={isDisabled} />
      </div>
    {/if}

    <div class="form-group">
      <label for="concurrency">Max Concurrency (1-500)</label>
      <input type="number" id="concurrency" bind:value={maxConcurrency} min="1" max="500" step="1" disabled={isDisabled} />
    </div>

    <button class="btn-primary" on:click={startParse} disabled={isDisabled || !sourceDir || !targetDir}>
      {isProcessing ? 'Processing...' : anotherOperationActive ? 'Another operation is in progress...' : 'Start Processing'}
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

  {#if success}
    <div class="alert alert-success">
      Processing completed successfully!
    </div>
  {/if}
</div>

<style>
  .parse {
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

  .description code {
    background-color: var(--secondary-bg);
    padding: 2px 6px;
    border-radius: 3px;
    font-family: monospace;
    font-size: 13px;
  }

  .form {
    background-color: var(--secondary-bg);
    padding: 24px;
    border-radius: 8px;
    margin-bottom: 24px;
  }

  .dir-input {
    display: flex;
    gap: 8px;
  }

  .dir-input input {
    flex: 1;
  }

  .dir-input button {
    flex-shrink: 0;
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

  input[type="checkbox"] {
    margin-right: 8px;
  }
</style>
