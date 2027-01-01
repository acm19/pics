<script>
  import { Rename, SelectDirectory } from '../../../bindings/github.com/acm19/pics/apps/ui/app.js';
  import { activeOperation, isOtherOperationActive } from '../operationStore.js';
  import { formatError } from '../dateFilter';

  let directory = '';
  let newName = '';
  let isProcessing = false;
  let error = '';
  let successMessage = '';

  async function selectDir() {
    if (isDisabled) return;
    try {
      const dir = await SelectDirectory();
      if (dir) {
        directory = dir;
        error = '';
        successMessage = '';
      }
    } catch (err) {
      error = formatError(err);
    }
  }

  function normaliseNewName(raw) {
    return raw.trim().split(/\s+/).filter(Boolean).join(' ');
  }

  async function startRename() {
    if (isDisabled) return;

    if (!directory) {
      error = 'Please select a date-based directory';
      return;
    }

    if (newName.includes('/') || newName.includes('\\') || newName.includes('\0')) {
      error = 'New name must not contain path separators or NUL bytes';
      return;
    }

    const normalisedName = normaliseNewName(newName);
    if (normalisedName === '.' || normalisedName === '..') {
      error = 'New name must not be "." or ".."';
      return;
    }

    if (!activeOperation.tryStart('rename')) return;
    isProcessing = true;
    error = '';
    successMessage = '';

    try {
      const updatedDir = await Rename({ directory, newName: normalisedName });
      if (updatedDir) {
        directory = updatedDir;
      }
      successMessage = updatedDir
        ? `Directory renamed successfully to: ${updatedDir}`
        : 'Directory renamed successfully!';
    } catch (err) {
      error = formatError(err);
    } finally {
      isProcessing = false;
      activeOperation.finish('rename');
    }
  }

  $: normalisedPreview = normaliseNewName(newName);
  $: anotherOperationActive = isOtherOperationActive($activeOperation, 'rename');
  $: isDisabled = isProcessing || anotherOperationActive;
</script>

<div class="rename">
  <h2>Rename Directory</h2>
  <p class="description">
    Rename a date-based directory and update all image, video (<code>videos/</code>), and paired live video
    (<code>live_videos/</code>) filenames accordingly.
    Expected format: <code>YYYY MM Month DD [name]</code>
  </p>

  <div class="form">
    <div class="form-group">
      <label for="directory">Date-Based Directory</label>
      <div class="dir-input">
        <input type="text" id="directory" bind:value={directory} readonly placeholder="Select date-based directory..." />
        <button on:click={selectDir} disabled={isDisabled}>Browse</button>
      </div>
      <p class="hint">Example: 2024 01 January 15 holiday</p>
    </div>

    <div class="form-group">
      <label for="newName">New Name (optional)</label>
      <input type="text" id="newName" bind:value={newName} placeholder="beach-trip (leave blank to remove suffix)" disabled={isDisabled} />
      <p class="hint">
        {#if normalisedPreview}
          Will rename to: YYYY MM Month DD {normalisedPreview}
        {:else}
          Leave blank to clear the suffix (e.g. 2024 01 January 15)
        {/if}
      </p>
    </div>

    <button class="btn-primary" on:click={startRename} disabled={isDisabled || !directory}>
      {isProcessing ? 'Renaming...' : anotherOperationActive ? 'Another operation is in progress...' : 'Rename Directory'}
    </button>
  </div>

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
  .rename {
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

  .hint {
    margin: 6px 0 0 0;
    font-size: 12px;
    color: var(--text-secondary);
    font-style: italic;
  }

  .btn-primary {
    width: 100%;
    padding: 12px;
    font-size: 16px;
    margin-top: 8px;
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
</style>
