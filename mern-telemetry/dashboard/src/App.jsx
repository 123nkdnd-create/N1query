import { useState, useEffect } from 'react'

export default function App() {
  const [alerts, setAlerts] = useState([])

  useEffect(() => {
    const fetchAlerts = () => {
      fetch('http://localhost:5000/api/alerts')
        .then(res => res.json())
        .then(data => setAlerts(data))
        .catch(err => console.error("API offline", err))
    }
    
    fetchAlerts()
    const interval = setInterval(fetchAlerts, 2000)
    return () => clearInterval(interval)
  }, [])

  return (
    <div style={{ padding: '2rem', fontFamily: 'system-ui, sans-serif' }}>
      <h1 style={{ color: '#111827' }}>Database AST Proxy Telemetry</h1>
      <div style={{ background: '#fee2e2', padding: '1.5rem', borderRadius: '8px', border: '1px solid #ef4444' }}>
        <h2 style={{ color: '#991b1b', marginTop: 0 }}>Active N+1 Cascades Detected</h2>
        <table style={{ width: '100%', textAlign: 'left', borderCollapse: 'collapse', marginTop: '1rem' }}>
          <thead>
            <tr style={{ borderBottom: '2px solid #ef4444', color: '#7f1d1d' }}>
              <th style={{ padding: '0.5rem' }}>Timestamp</th>
              <th style={{ padding: '0.5rem' }}>Normalized SQL Structure (AST Hash)</th>
            </tr>
          </thead>
          <tbody>
            {alerts.length === 0 ? (
              <tr><td colSpan="2" style={{ padding: '1rem', color: '#991b1b' }}>Listening for anomalous database traffic...</td></tr>
            ) : (
              alerts.map((a, i) => (
                <tr key={i} style={{ borderBottom: '1px solid #fca5a5' }}>
                  <td style={{ padding: '0.5rem', color: '#7f1d1d' }}>{new Date(a.timestamp).toLocaleTimeString()}</td>
                  <td style={{ padding: '0.5rem', fontFamily: 'monospace', color: '#111827' }}>{a.query_structure}</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </div>
  )
}