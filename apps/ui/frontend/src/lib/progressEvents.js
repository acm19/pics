export function extractProgressData(event) {
  const data = event?.data;
  return data && typeof data === 'object' && !Array.isArray(data) ? data : null;
}

export function subscribeProgress(eventsApi, onProgress, eventName = 'progress') {
  return eventsApi.On(eventName, (event) => {
    const data = extractProgressData(event);
    if (data) {
      onProgress(data);
    }
  });
}
