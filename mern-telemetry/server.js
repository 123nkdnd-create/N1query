const express = require('express');
const mongoose = require('mongoose');
const cors = require('cors');

const app = express();
app.use(express.json());
app.use(cors());

app.get('/healthz', (req, res) => {
    res.sendStatus(mongoose.connection.readyState === 1 ? 200 : 503);
});

const MONGO_URI = process.env.MONGO_URI;
if (!MONGO_URI) {
    throw new Error('MONGO_URI environment variable is required');
}
mongoose.connect(MONGO_URI)
  .then(() => console.log('MongoDB Connected successfully'))
  .catch(err => console.error('MongoDB connection error:', err));

const AlertSchema = new mongoose.Schema({
    query_structure: String,
    timestamp: Date,
    reason: String,
    observed_count: Number,
    baseline_mean: Number,
    baseline_stddev: Number,
    baseline_samples: Number,
    threshold: Number,
    deviation_score: Number
});
const Alert = mongoose.model('Alert', AlertSchema);

// Go Proxy sends N+1 alerts here
app.post('/api/alerts', async (req, res) => {
    try {
        await Alert.create(req.body);
        res.sendStatus(200);
    } catch (e) {
        res.sendStatus(500);
    }
});

// React Dashboard fetches alerts from here
app.get('/api/alerts', async (req, res) => {
    try {
        const alerts = await Alert.find().sort({ timestamp: -1 }).limit(50);
        res.json(alerts);
    } catch (e) {
        res.status(500).json({ error: 'Failed to fetch alerts' });
    }
});

app.listen(5000, () => console.log('Telemetry API running on port 5000'));