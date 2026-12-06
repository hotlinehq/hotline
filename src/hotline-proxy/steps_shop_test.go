package proxy_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/cucumber/godog"
	"go.yaml.in/yaml/v3"
)

// shopSteps drive the proxy with the apis of the shop example's config,
// testdata/aws/hotline-proxy.yaml: each its stable spec and its overlay.
func shopSteps(sc *godog.ScenarioContext, sut *awsSUT) {
	var host string
	sc.Step(`^the shop api (\S+)$`, func(name string) error {
		var err error
		host, err = sut.exampleAPI(name)
		return err
	})
	sc.Step(`^AWS answers (\d+) with the json body (.*)$`, func(status int, body string) error {
		sut.awsAnswers(host, status, []byte(body))
		return nil
	})
	sc.Step(`^KMS answers with a signature of (\d+) bytes$`, func(size int) error {
		return sut.kmsSigns(host, size)
	})
	sc.Step(`^the app calls (\S+) with the json body (.*)$`, func(target, body string) error {
		return sut.awsCall(host, target, body)
	})
	sc.Step(`^the app puts a Kinesis record holding (.*)$`, func(data string) error {
		body, err := json.Marshal(map[string]string{
			"StreamName": "shop-events", "PartitionKey": "A-1001",
			"Data": base64.StdEncoding.EncodeToString([]byte(data)),
		})
		if err != nil {
			return err
		}
		return sut.awsCall(host, "Kinesis_20131202.PutRecord", string(body))
	})
	shopNewerSteps(sc, sut, &host)
}

// awsAnswers makes the AWS host answer every call with status and body,
// in the content type the call was sent in.
func (sut *awsSUT) awsAnswers(host string, status int, body []byte) {
	sut.vendors.vendor(host).setAnswer(func(rw http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		rw.Header().Set("Content-Type", r.Header.Get("Content-Type"))
		rw.WriteHeader(status)
		_, _ = rw.Write(body)
	})
}

// kmsSigns makes KMS answer a Sign call with a signature of size bytes. An
// ML-DSA-87 signature is 4,627 bytes: 6,172 characters of base64, more than
// the 6,144 bytes KMS allows for the field, counted as characters.
func (sut *awsSUT) kmsSigns(host string, size int) error {
	body, err := json.Marshal(map[string]string{
		"KeyId":            "arn:aws:kms:eu-west-1:111122223333:key/fake",
		"Signature":        base64.StdEncoding.EncodeToString(make([]byte, size)),
		"SigningAlgorithm": "ML_DSA_SHAKE_256",
	})
	if err != nil {
		return err
	}
	sut.awsAnswers(host, http.StatusOK, body)
	return nil
}

// exampleAPI adds the named api of the shop example's config, with its spec and
// overlays, used by the app's integration, and gives its host.
func (sut *awsSUT) exampleAPI(name string) (string, error) {
	dir := filepath.Join("testdata", "aws")
	data, err := os.ReadFile(filepath.Join(dir, "hotline-proxy.yaml")) //nolint:gosec // the test's own file
	if err != nil {
		return "", err
	}
	var config struct {
		APIs map[string]struct {
			Hosts    []string `yaml:"hosts"`
			Spec     string   `yaml:"spec"`
			Overlays []string `yaml:"overlays"`
		} `yaml:"apis"`
	}
	if err := yaml.Unmarshal(data, &config); err != nil {
		return "", err
	}
	api, ok := config.APIs[name]
	if !ok {
		return "", failf("the shop config has no api %s", name)
	}
	copyFile := func(from string) (string, error) {
		content, err := os.ReadFile(filepath.Join(dir, from)) //nolint:gosec // files the test's config names
		to := "specs/" + strings.NewReplacer("/", "-", "..-", "").Replace(from)
		sut.proxy.writeFile(to, string(content))
		return "./" + to, err
	}
	spec, err := copyFile(api.Spec)
	if err != nil {
		return "", err
	}
	var overlays []string
	for _, o := range api.Overlays {
		path, err := copyFile(o)
		if err != nil {
			return "", err
		}
		overlays = append(overlays, path)
	}
	line := sut.apis.api(name, "    hosts: ["+api.Hosts[0]+"]\n    spec: "+spec+"\n    overlays: ["+strings.Join(overlays, ", ")+"]\n")
	sut.apis.addIntegration(integration(sut.app.appID, line))
	return api.Hosts[0], nil
}

// awsCall sends one call on AWS's JSON protocol, as the SDK signs it, to
// the host, naming the action in X-Amz-Target.
func (sut *awsSUT) awsCall(host, target, body string) error {
	// DynamoDB, SQS and Step Functions speak AWS JSON 1.0, the others 1.1.
	version := "1.1"
	for _, prefix := range []string{"DynamoDB_", "AmazonSQS.", "AWSStepFunctions."} {
		if strings.HasPrefix(target, prefix) {
			version = "1.0"
		}
	}
	lines := []string{
		"Content-Type: application/x-amz-json-" + version,
		"Authorization: AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20261101/eu-west-1/x/aws4_request, SignedHeaders=host;x-amz-date;x-amz-target, Signature=0",
		"X-Amz-Date: 20261101T100000Z",
		"X-Amz-Target: " + target,
	}
	if sut.app.appID != "" {
		lines = append([]string{basic(sut.app.appID + ":x")}, lines...)
	}
	return sut.app.send(request{
		method:  http.MethodPost,
		target:  "http://" + host + "/",
		headers: lines,
		body:    strings.NewReader(body),
		length:  len(body),
	})
}

// shopNewerSteps drive the shop's apis on AWS's query protocol (SNS and
// STS) and its REST and JSON protocol (Lambda and SES).
func shopNewerSteps(sc *godog.ScenarioContext, sut *awsSUT, api *string) {
	host := func() (string, error) {
		if *api == "" {
			return "", failf("no shop api was added")
		}
		return *api, nil
	}
	sc.Step(`^AWS answers (\d+)(?: with "([^"]*)")? and the (xml|json) body (.*)$`, func(status int, headers, kind, body string) error {
		h, err := host()
		if err != nil {
			return err
		}
		contentType := map[string]string{"xml": "text/xml", "json": "application/json"}[kind]
		sut.vendors.vendor(h).setAnswer(func(rw http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			rw.Header().Set("Content-Type", contentType)
			for _, line := range strings.Split(headers, ";") {
				if name, value, ok := strings.Cut(line, ":"); ok {
					rw.Header().Set(strings.TrimSpace(name), strings.TrimSpace(value))
				}
			}
			rw.WriteHeader(status)
			_, _ = rw.Write([]byte(body))
		})
		return nil
	})
	sc.Step(`^the app sends AWS the form body (.*)$`, func(body string) error {
		h, err := host()
		if err != nil {
			return err
		}
		return sut.restCall(h, http.MethodPost, "/", "application/x-www-form-urlencoded", body)
	})
	sc.Step(`^the app publishes (.+) to the topic (\S+)$`, func(message, topic string) error {
		h, err := host()
		if err != nil {
			return err
		}
		body := url.Values{"Action": {"Publish"}, "Version": {"2010-03-31"}, "TopicArn": {topic}, "Message": {message}}.Encode()
		return sut.restCall(h, http.MethodPost, "/", "application/x-www-form-urlencoded", body)
	})
	sc.Step(`^the app takes on the role (\S+)$`, func(role string) error {
		h, err := host()
		if err != nil {
			return err
		}
		body := url.Values{"Action": {"AssumeRole"}, "Version": {"2011-06-15"}, "RoleArn": {role}, "RoleSessionName": {"invoices"}}.Encode()
		return sut.restCall(h, http.MethodPost, "/", "application/x-www-form-urlencoded", body)
	})
	sc.Step(`^the app sends AWS POST (\S+) with the (\S+) body (.*)$`, func(path, contentType, body string) error {
		h, err := host()
		if err != nil {
			return err
		}
		return sut.restCall(h, http.MethodPost, path, contentType, body)
	})
	sc.Step(`^the record's url.full ends with (\S+)$`, func(end string) error {
		record, err := sut.otlp.record()
		if err != nil {
			return err
		}
		if full := fmt.Sprint(record["url.full"]); !strings.HasSuffix(full, end) {
			return failf("the record's url.full is %s", full)
		}
		return nil
	})
	sc.Step(`^the record keeps the response header (\S+) as (\S+)$`, func(name, value string) error {
		record, err := sut.otlp.record()
		if err != nil {
			return err
		}
		if got := fmt.Sprint(record["http.response.header."+strings.ToLower(name)]); !strings.Contains(got, value) {
			return failf("the record has the response header %s %s", name, got)
		}
		return nil
	})
	sc.Step(`^no record and no span holds (.+)$`, func(list string) error {
		var all []string
		for _, r := range sut.otlp.records() {
			all = append(all, fmt.Sprint(r.attrs))
		}
		for _, s := range sut.otlp.first().spans() {
			all = append(all, fmt.Sprint(s.attrs))
		}
		if len(all) == 0 {
			return failf("the receiver got nothing to look at")
		}
		text := strings.Join(all, "\n")
		for _, value := range strings.Split(list, " or ") {
			if value = strings.Trim(value, `"`); strings.Contains(text, value) {
				return failf("a record or span holds %s", value)
			}
		}
		return nil
	})
	sc.Step(`^the first invoices record is AssumeRole, and checkout made no SQS call$`, func() error {
		var first string
		for _, r := range sut.otlp.records() {
			id, template := fmt.Sprint(r.attrs["hotline.integration.id"]), fmt.Sprint(r.attrs["url.template"])
			if id == "invoices" && first == "" {
				first = template
			}
			if id == "checkout" && r.attrs["server.address"] == sqsHost {
				return failf("checkout called SQS: %s", template)
			}
		}
		if first != "/#Action=AssumeRole" {
			return failf("the first invoices record is %s", first)
		}
		return nil
	})
	sc.Step(`^the (checkout|invoices) record for (\S+) has the (request|response) results (.+)$`, func(id, template, side, want string) error {
		for _, r := range sut.otlp.records() {
			if r.attrs["hotline.integration.id"] != id || r.attrs["url.template"] != template {
				continue
			}
			got, err := resultsOf(r.attrs, side)
			if err != nil {
				return err
			}
			if strings.Join(got, "; ") != want {
				return failf("the %s results are %q, want %q", side, strings.Join(got, "; "), want)
			}
			return nil
		}
		return failf("no %s record for %s", id, template)
	})
}

// restCall sends one signed call with a body to the host.
func (sut *awsSUT) restCall(host, method, path, contentType, body string) error {
	lines := []string{
		"Content-Type: " + contentType,
		"Authorization: AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20261101/eu-west-1/x/aws4_request, SignedHeaders=host;x-amz-date, Signature=0",
		"X-Amz-Date: 20261101T100000Z",
	}
	if sut.app.appID != "" {
		lines = append([]string{basic(sut.app.appID + ":x")}, lines...)
	}
	return sut.app.send(request{method: method, target: "http://" + host + path, headers: lines, body: strings.NewReader(body), length: len(body)})
}
