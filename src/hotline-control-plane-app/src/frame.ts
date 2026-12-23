// What the app and the frame with the documentation of a spec say to each other. The
// app sends the text of the spec once the frame is ready, and the frame says how it went.
export const framePath = '/documentation.html';

export const frameSays = { ready: 'ready', done: 'done', failed: 'failed' } as const;
