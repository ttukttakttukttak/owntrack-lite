import React from 'react';
import ReactDOM from 'react-dom/client';
import { App } from './App';
import { ReportPage } from './components/ReportPage';
import { SharingPage } from './components/SharingPage';
import './index.css';

const pathname = window.location.pathname;
const isReportRoute = pathname === '/report';
const sharingMatch = pathname.match(/^\/sharing\/([^/]+)\/?$/);

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    {isReportRoute ? (
      <ReportPage />
    ) : sharingMatch ? (
      <SharingPage slug={decodeURIComponent(sharingMatch[1])} />
    ) : (
      <App />
    )}
  </React.StrictMode>
);
