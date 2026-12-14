// SPDX-License-Identifier: GPL-2.0-only
/*
 * SI-EN SN7326 I2C key-scan controller (Alcatel Go Flip 3 T9/navigation keypad).
 *
 * Protocol (public MSM8909 vendor notes): config register 0x08, key event
 * register 0x10 holding DN (more events pending), KS (press/release) and a
 * 6-bit key position KM. INT is active low and released by reading 0x10.
 *
 * ASSUMPTIONS TO VERIFY ON HARDWARE (every event is logged raw + MSC_SCAN):
 *   KS = bit 6 (1 = pressed), DN = bit 7 (1 = more pending), KM = bits 5:0,
 *   row = KM >> 3, col = KM & 7.
 */
#include <linux/bits.h>
#include <linux/delay.h>
#include <linux/gpio/consumer.h>
#include <linux/i2c.h>
#include <linux/input.h>
#include <linux/input/matrix_keypad.h>
#include <linux/interrupt.h>
#include <linux/module.h>
#include <linux/of.h>

#define SN7326_REG_CONFIG	0x08
#define SN7326_REG_KEY		0x10
#define SN7326_KS		BIT(6)
#define SN7326_DN		BIT(7)
#define SN7326_KM		GENMASK(5, 0)
#define SN7326_ROWS		8
#define SN7326_COLS		8
#define SN7326_ROW_SHIFT	3

static bool raw_log = true;
module_param(raw_log, bool, 0644);
MODULE_PARM_DESC(raw_log, "log every raw key event byte (for bit-layout verification)");

struct sn7326 {
	struct i2c_client *client;
	struct input_dev *input;
	unsigned short keycodes[SN7326_ROWS * SN7326_COLS];
};

static irqreturn_t sn7326_irq(int irq, void *data)
{
	struct sn7326 *kp = data;
	int i, v;

	for (i = 0; i < 16; i++) {
		unsigned int km, row, col, idx;
		bool pressed;

		v = i2c_smbus_read_byte_data(kp->client, SN7326_REG_KEY);
		if (v < 0) {
			dev_err_ratelimited(&kp->client->dev, "read 0x10 failed: %d\n", v);
			break;
		}
		if (!v)
			break;

		km = v & SN7326_KM;
		row = km >> SN7326_ROW_SHIFT;
		col = km & (SN7326_COLS - 1);
		pressed = v & SN7326_KS;
		idx = MATRIX_SCAN_CODE(row, col, SN7326_ROW_SHIFT);

		if (raw_log)
			dev_info(&kp->client->dev, "raw=0x%02x km=%u r%u c%u %s code=%u\n",
				 v, km, row, col, pressed ? "down" : "up", kp->keycodes[idx]);

		input_event(kp->input, EV_MSC, MSC_SCAN, v);
		input_report_key(kp->input, kp->keycodes[idx], pressed);
		input_sync(kp->input);

		if (!(v & SN7326_DN))
			break;
	}
	return IRQ_HANDLED;
}

static int sn7326_probe(struct i2c_client *client)
{
	struct device *dev = &client->dev;
	struct gpio_desc *reset;
	struct sn7326 *kp;
	int ret, cfg;

	kp = devm_kzalloc(dev, sizeof(*kp), GFP_KERNEL);
	if (!kp)
		return -ENOMEM;
	kp->client = client;

	/* reset-gpios is active low: assert, then release the chip */
	reset = devm_gpiod_get_optional(dev, "reset", GPIOD_OUT_HIGH);
	if (IS_ERR(reset))
		return dev_err_probe(dev, PTR_ERR(reset), "reset gpio\n");
	if (reset) {
		usleep_range(5000, 6000);
		gpiod_set_value_cansleep(reset, 0);
		usleep_range(10000, 12000);
	}

	cfg = i2c_smbus_read_byte_data(client, SN7326_REG_CONFIG);
	if (cfg < 0)
		return dev_err_probe(dev, cfg, "chip not responding at 0x%02x\n", client->addr);
	/* drain any stale event so INT is released */
	i2c_smbus_read_byte_data(client, SN7326_REG_KEY);

	kp->input = devm_input_allocate_device(dev);
	if (!kp->input)
		return -ENOMEM;
	kp->input->name = "sn7326-keypad";
	kp->input->id.bustype = BUS_I2C;

	ret = matrix_keypad_build_keymap(NULL, NULL, SN7326_ROWS, SN7326_COLS,
					 kp->keycodes, kp->input);
	if (ret)
		return dev_err_probe(dev, ret, "keymap\n");

	input_set_capability(kp->input, EV_MSC, MSC_SCAN);
	__set_bit(EV_REP, kp->input->evbit);

	ret = input_register_device(kp->input);
	if (ret)
		return ret;

	ret = devm_request_threaded_irq(dev, client->irq, NULL, sn7326_irq,
					IRQF_ONESHOT, "sn7326", kp);
	if (ret)
		return dev_err_probe(dev, ret, "irq %d\n", client->irq);

	dev_info(dev, "SN7326 keypad ready (config 0x%02x, irq %d)\n", cfg, client->irq);
	return 0;
}

static const struct of_device_id sn7326_of_match[] = {
	{ .compatible = "si-en,sn7326" },
	{ }
};
MODULE_DEVICE_TABLE(of, sn7326_of_match);

static struct i2c_driver sn7326_driver = {
	.driver = {
		.name = "sn7326",
		.of_match_table = sn7326_of_match,
	},
	.probe = sn7326_probe,
};
module_i2c_driver(sn7326_driver);

MODULE_DESCRIPTION("SI-EN SN7326 I2C keypad scanner");
MODULE_LICENSE("GPL");
