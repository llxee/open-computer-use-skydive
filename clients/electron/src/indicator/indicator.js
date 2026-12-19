'use strict';

// Local, main-process-controlled capture indicator surface.
// It has no Node integration, no preload bridge, no network access, and no IPC.
document.documentElement.dataset.surface = 'capture-indicator';
