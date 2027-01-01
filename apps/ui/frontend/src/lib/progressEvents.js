export function extractProgressData(event) {
  const data = event?.data;
  return data && typeof data === 'object' && !Array.isArray(data) ? data : null;
}

export function subscribeProgress(eventsApi, onProgress) {
  return eventsApi.On('progress', (event) => {
    const data = extractProgressData(event);
    if (data) {
      onProgress(data);
    }
  });
}
